package kinescopecompat

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"media-service/internal/db"
	"media-service/internal/kinescopecompat/kstatus"
	"media-service/internal/video"
)

// Videos (contract §7).

// videoOrderSQL maps sortable public fields to SQL expressions (a whitelist: only these strings
// ever reach the ORDER BY clause).
var videoOrderSQL = map[string]string{
	"created_at": "created_at",
	"updated_at": "updated_at",
	"title":      "lower(title)",
	"duration":   "duration_seconds",
}

var videoOrderFields = []string{"created_at", "updated_at", "title", "duration"}

// statusSQL is the condition for one compat status; strict is the tenant's compat_strict_done.
func statusSQL(k string, strict bool) (string, bool) {
	s := strconv.FormatBool(strict)
	expired := "'" + strings.ReplaceAll(video.ReasonUploadExpired, "'", "''") + "'"
	switch k {
	case kstatus.Pending:
		return "status = 'created'", true
	case kstatus.Uploading:
		return "status = 'uploading'", true
	case kstatus.PreProcessing:
		return "status = 'uploaded'", true
	case kstatus.Processing:
		return "(status = 'processing' OR (" + s + " AND status = 'ready' AND partial))", true
	case kstatus.Done:
		return "(status = 'ready' AND (NOT partial OR NOT " + s + "))", true
	case kstatus.Error:
		return "(status = 'failed' AND failure_reason IS DISTINCT FROM " + expired + ")", true
	case kstatus.Aborted:
		return "(status = 'failed' AND failure_reason = " + expired + ")", true
	}
	return "", false
}

func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

func (a *api) listVideos(w http.ResponseWriter, r *http.Request) {
	q, err := parseList(r, videoOrderFields, []orderItem{{Field: "created_at", Desc: true}})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	t, err := a.tenant(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	qs := r.URL.Query()
	conds := []string{"tenant_id = $1", "deleted_at IS NULL"}
	args := []any{t.ID}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }

	if raw := qs.Get("project_id"); raw != "" {
		pid, err := parseID("project_id", raw)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		if !f.hasProject(pid) {
			writeErr(w, r, errValidation("project_id", "not exists", "project_id is not a project of this workspace"))
			return
		}
		ids, root := f.projectVideoFolders(pid)
		c := "folder_id = ANY(" + arg(ids) + "::uuid[])"
		if root {
			c = "(" + c + " OR folder_id IS NULL)"
		}
		conds = append(conds, c)
	}
	if raw := qs.Get("folder_id"); raw != "" {
		fid, err := parseID("folder_id", raw)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		if _, ok := f.byID[fid]; !ok {
			writeErr(w, r, errValidation("folder_id", "not exists", "folder_id is not a folder of this workspace"))
			return
		}
		conds = append(conds, "folder_id = "+arg(fid)+"::uuid")
	}
	if sts := append(qs["status[]"], qs["status"]...); len(sts) > 0 {
		var or []string
		for _, s := range sts {
			c, ok := statusSQL(s, t.CompatStrictDone)
			if !ok {
				writeErr(w, r, errValidation("status", "oneof", "status must be one of "+strings.Join(kstatus.All, ", ")))
				return
			}
			or = append(or, c)
		}
		conds = append(conds, "("+strings.Join(or, " OR ")+")")
	}
	if raws := append(qs["video_ids[]"], qs["video_ids"]...); len(raws) > 0 {
		var ids []string
		for _, raw := range raws {
			id, err := a.resolveVideoID(r.Context(), raw)
			var ae *apiError
			if errors.As(err, &ae) && ae.Code == codeNotFound {
				continue // unknown ids simply match nothing
			}
			if err != nil {
				writeErr(w, r, err)
				return
			}
			ids = append(ids, id)
		}
		conds = append(conds, "id = ANY("+arg(ids)+"::uuid[])")
	}
	if s := strings.TrimSpace(qs.Get("q")); s != "" {
		conds = append(conds, "title ILIKE "+arg(likePattern(s))+` ESCAPE '\'`)
	}
	where := strings.Join(conds, " AND ")
	var total int
	if err := a.pool.QueryRow(r.Context(), "SELECT count(*) FROM videos WHERE "+where, args...).Scan(&total); err != nil {
		writeErr(w, r, err)
		return
	}
	var order []string
	for _, o := range q.Order {
		dir := " ASC NULLS LAST"
		if o.Desc {
			dir = " DESC NULLS LAST"
		}
		order = append(order, videoOrderSQL[o.Field]+dir)
	}
	sql := "SELECT id FROM videos WHERE " + where + " ORDER BY " + strings.Join(append(order, "id"), ", ") +
		" LIMIT " + strconv.Itoa(q.PerPage) + " OFFSET " + strconv.Itoa(q.offset())
	rows, err := a.pool.Query(r.Context(), sql, args...) // #nosec G202 -- only whitelisted identifiers are concatenated
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			writeErr(w, r, err)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeErr(w, r, err)
		return
	}
	vs, err := a.q.CompatVideosByIDs(r.Context(), db.CompatVideosByIDsParams{TenantID: t.ID, Ids: ids})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	slices.SortFunc(vs, func(x, y db.Video) int { return slices.Index(ids, x.ID) - slices.Index(ids, y.ID) })
	out, err := a.videoViews(r.Context(), t, f, vs)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"meta": q.meta(total), "data": nonNilSlice(out)})
}

// writeVideo responds with the full video object of v.
func (a *api) writeVideo(w http.ResponseWriter, r *http.Request, t db.Tenant, v db.Video) {
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.videoViews(r.Context(), t, f, []db.Video{v})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, out[0])
}

// loadVideo resolves {video_id} for the caller's tenant.
func (a *api) loadVideo(r *http.Request) (db.Tenant, db.Video, error) {
	t, err := a.tenant(r)
	if err != nil {
		return t, db.Video{}, err
	}
	v, err := a.resolveVideo(r.Context(), t.ID, chi.URLParam(r, "video_id"))
	return t, v, err
}

func (a *api) getVideo(w http.ResponseWriter, r *http.Request) {
	t, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	a.writeVideo(w, r, t, v)
}

func videoErr(err error) error {
	switch {
	case errors.Is(err, video.ErrNotFound), errors.Is(err, video.ErrDeleted):
		return errNotFound()
	case errors.Is(err, video.ErrInvalidArgument):
		return errValidation("body", "invalid", strings.TrimPrefix(err.Error(), video.ErrInvalidArgument.Error()+": "))
	}
	return err
}

func (a *api) updateVideo(w http.ResponseWriter, r *http.Request) {
	t, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Title                      *string   `json:"title"`
		Description                *string   `json:"description"`
		PrivacyType                *string   `json:"privacy_type"`
		PrivacyDomains             *[]string `json:"privacy_domains"`
		AdditionalMaterialsEnabled *bool     `json:"additional_materials_enabled"`
		Tags                       *[]string `json:"tags"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.AdditionalMaterialsEnabled != nil && *in.AdditionalMaterialsEnabled {
		writeErr(w, r, errNotSupported("additional materials"))
		return
	}
	p := video.DetailsPatch{Title: in.Title, Description: in.Description}
	if in.Tags != nil {
		p.Tags = nonNil(*in.Tags)
		for _, tag := range p.Tags {
			if strings.TrimSpace(tag) == "" || len(tag) > 100 {
				writeErr(w, r, errValidation("tags", "invalid", "tags must be 1-100 characters"))
				return
			}
		}
	}
	if in.PrivacyType != nil {
		if !validPrivacyType(*in.PrivacyType) {
			writeErr(w, r, errValidation("privacy_type", "oneof", "privacy_type must be anywhere, nowhere or custom"))
			return
		}
		p.SetPrivacy, p.PrivacyType = true, in.PrivacyType
	}
	if in.PrivacyDomains != nil {
		ds, err := cleanDomains("privacy_domains", *in.PrivacyDomains)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		p.PrivacyDomains = ds
	}
	nv, err := a.videos.UpdateDetails(r.Context(), t.ID, v.ID, p)
	if err != nil {
		writeErr(w, r, videoErr(err))
		return
	}
	a.writeVideo(w, r, t, nv)
}

func (a *api) moveVideo(w http.ResponseWriter, r *http.Request) {
	t, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		ProjectID *string `json:"project_id"`
		FolderID  *string `json:"folder_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	pid, err := parseOptionalID("project_id", in.ProjectID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	fid, err := parseOptionalID("folder_id", in.FolderID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if pid == nil && fid == nil {
		writeErr(w, r, errValidation("project_id", "required", "project_id or folder_id is required"))
		return
	}
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if fid != nil && pid != nil && *fid == *pid { // folder_id = project id: the project's top level
		fid = nil
	}
	var target *string
	if fid == nil {
		if !f.hasProject(*pid) {
			writeErr(w, r, errValidation("project_id", "not exists", "project_id is not a project of this workspace"))
			return
		}
		target = f.projectRootParent(*pid)
	} else {
		if _, ok := f.byID[*fid]; !ok || f.isProject(*fid) || (pid != nil && !f.inProject(*fid, *pid)) {
			writeErr(w, r, &apiError{Status: http.StatusBadRequest, Code: codeFolderNotFound, Message: "folder not found",
				Invalid: []invalidParam{{Name: "folder_id", Reason: "not exists", Message: "folder_id is not a folder of this project"}}})
			return
		}
		target = fid
	}
	nv, err := a.videos.Move(r.Context(), t.ID, v.ID, target)
	if err != nil {
		writeErr(w, r, videoErr(err))
		return
	}
	a.writeVideo(w, r, t, nv)
}

func (a *api) deleteVideo(w http.ResponseWriter, r *http.Request) {
	t, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if err := a.videos.Delete(r.Context(), t.ID, v.ID); err != nil {
		writeErr(w, r, videoErr(err))
		return
	}
	writeSuccess(w)
}
