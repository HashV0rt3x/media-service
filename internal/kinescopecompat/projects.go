package kinescopecompat

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"media-service/internal/db"
	"media-service/internal/folder"
	"media-service/internal/tenant"
)

// Projects and folders (contract §6, decisions D1 and D5).

func folderErr(err error) error {
	switch {
	case errors.Is(err, folder.ErrName):
		return errValidation("name", "required", err.Error())
	case errors.Is(err, folder.ErrExists):
		return errValidation("name", "exists", err.Error())
	case errors.Is(err, folder.ErrDepth), errors.Is(err, folder.ErrCycle), errors.Is(err, folder.ErrProject):
		return errValidation("parent_id", "oneof", err.Error())
	case errors.Is(err, folder.ErrNotFound):
		return errNotFound()
	case errors.Is(err, folder.ErrNotEmpty):
		return errConflict("not empty: move or delete its videos and folders first")
	}
	return err
}

func validPrivacyType(s string) bool { return s == "anywhere" || s == "nowhere" || s == "custom" }

// cleanDomains validates privacy domains with the same rules as the tenant's allowed domains.
func cleanDomains(field string, ds []string) ([]string, error) {
	out, err := tenant.NormalizeDomains(ds)
	if err != nil {
		return nil, errValidation(field, "hostname", err.Error())
	}
	return nonNil(out), nil
}

// loadProject returns the tenant, its forest and a project id from the URL (400/404 otherwise).
func (a *api) loadProject(r *http.Request) (db.Tenant, *forest, string, error) {
	t, err := a.tenant(r)
	if err != nil {
		return t, nil, "", err
	}
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		return t, nil, "", err
	}
	id, err := parseID("project_id", chi.URLParam(r, "project_id"))
	if err != nil {
		return t, nil, "", err
	}
	if !f.hasProject(id) {
		return t, nil, "", errNotFound()
	}
	return t, f, id, nil
}

func (a *api) listProjects(w http.ResponseWriter, r *http.Request) {
	q, err := parseList(r, []string{"name", "created_at", "updated_at"}, []orderItem{{Field: "name"}})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	switch r.URL.Query().Get("catalog_type") {
	case "", "vod":
	case "live":
		writeErr(w, r, errNotSupported("live catalogs"))
		return
	default:
		writeErr(w, r, errValidation("catalog_type", "oneof", "catalog_type must be vod or live"))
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
	ps := []projectJSON{f.projectView(f.defaultP)}
	for _, id := range f.children[""] {
		if f.isProject(id) {
			ps = append(ps, f.projectView(id))
		}
	}
	sortBy(ps, q.Order, func(p projectJSON, field string) string {
		switch field {
		case "name":
			return strings.ToLower(p.Name)
		case "updated_at":
			if p.UpdatedAt != nil {
				return *p.UpdatedAt
			}
		}
		return p.CreatedAt
	})
	writeJSON(w, http.StatusOK, map[string]any{"meta": q.meta(len(ps)), "data": window(ps, q)})
}

// sortBy orders items by the requested fields (string keys; timestamps sort lexically).
func sortBy[T any](items []T, order []orderItem, key func(T, string) string) {
	slices.SortStableFunc(items, func(x, y T) int {
		for _, o := range order {
			c := strings.Compare(key(x, o.Field), key(y, o.Field))
			if o.Desc {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return 0
	})
}

func (a *api) getProject(w http.ResponseWriter, r *http.Request) {
	_, f, id, err := a.loadProject(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.projectView(id))
}

type projectWrite struct {
	Name           *string   `json:"name"`
	PrivacyType    *string   `json:"privacy_type"`
	PrivacyDomains *[]string `json:"privacy_domains"`
	PlayerID       *string   `json:"player_id"`
	Encrypted      *bool     `json:"encrypted"`
	CatalogType    *string   `json:"catalog_type"`
	ApplyToVideos  *bool     `json:"apply_to_videos"`
}

// privacy validates privacy_type/privacy_domains of a create or update.
func (p projectWrite) privacy(required bool) (*string, []string, error) {
	if p.PrivacyType == nil && required {
		return nil, nil, errValidation("privacy_type", "required", "privacy_type is required")
	}
	if p.PrivacyType != nil && !validPrivacyType(*p.PrivacyType) {
		return nil, nil, errValidation("privacy_type", "oneof", "privacy_type must be anywhere, nowhere or custom")
	}
	if p.PrivacyDomains == nil {
		if required {
			return nil, nil, errValidation("privacy_domains", "required", "privacy_domains is required")
		}
		return p.PrivacyType, nil, nil
	}
	ds, err := cleanDomains("privacy_domains", *p.PrivacyDomains)
	return p.PrivacyType, ds, err
}

func (a *api) createProject(w http.ResponseWriter, r *http.Request) {
	var in projectWrite
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.Encrypted != nil && *in.Encrypted {
		writeErr(w, r, errNotSupported("encrypted (DRM) projects"))
		return
	}
	if in.CatalogType != nil && *in.CatalogType == "live" {
		writeErr(w, r, errNotSupported("live catalogs"))
		return
	}
	if in.Name == nil {
		writeErr(w, r, errValidation("name", "required", "name is required"))
		return
	}
	pt, ds, err := in.privacy(true)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	t, err := a.tenant(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.folders.Create(r.Context(), folder.CreateParams{TenantID: t.ID, Name: *in.Name, Kind: folder.KindProject,
		PrivacyType: *pt, PrivacyDomains: ds})
	if err != nil {
		writeErr(w, r, folderErr(err))
		return
	}
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.projectView(p.ID))
}

func (a *api) updateProject(w http.ResponseWriter, r *http.Request) {
	t, f, id, err := a.loadProject(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in projectWrite
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	pt, ds, err := in.privacy(false)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ctx := r.Context()
	if id == f.defaultP {
		if in.Name != nil || pt != nil || ds != nil {
			writeErr(w, r, errValidation("project_id", "oneof", "the default project holds videos outside every project; it cannot be renamed or restricted"))
			return
		}
	} else {
		p := f.byID[id]
		if in.Name != nil {
			if p, err = a.folders.Rename(ctx, p, *in.Name); err != nil {
				writeErr(w, r, folderErr(err))
				return
			}
		}
		if pt != nil || ds != nil {
			np := p.PrivacyType
			if pt != nil {
				np = *pt
			}
			if ds == nil {
				ds = nonNil(p.PrivacyDomains)
			}
			if _, err := a.q.SetProjectPrivacy(ctx, db.SetProjectPrivacyParams{ID: id, PrivacyType: np, PrivacyDomains: ds}); err != nil {
				writeErr(w, r, err)
				return
			}
		}
	}
	if in.ApplyToVideos != nil && *in.ApplyToVideos {
		ids, root := f.projectVideoFolders(id)
		if _, err := a.q.CompatInheritPrivacyInFolders(ctx, db.CompatInheritPrivacyInFoldersParams{TenantID: t.ID, FolderIds: ids}); err != nil {
			writeErr(w, r, err)
			return
		}
		if root {
			if _, err := a.q.CompatInheritPrivacyAtRoot(ctx, t.ID); err != nil {
				writeErr(w, r, err)
				return
			}
		}
	}
	if f, err = a.loadForest(ctx, t); err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.projectView(id))
}

// deleteProject refuses a non-empty project with 409 (decision D5; contract §15 #6).
func (a *api) deleteProject(w http.ResponseWriter, r *http.Request) {
	_, f, id, err := a.loadProject(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if id == f.defaultP {
		writeErr(w, r, errConflict("the default project cannot be deleted"))
		return
	}
	if _, _, err := a.folders.Delete(r.Context(), f.byID[id], a.videos, false); err != nil {
		writeErr(w, r, folderErr(err))
		return
	}
	writeSuccess(w)
}

// ---- folders ------------------------------------------------------------------------------

func (a *api) loadFolder(r *http.Request) (db.Tenant, *forest, db.Folder, error) {
	t, f, project, err := a.loadProject(r)
	if err != nil {
		return t, nil, db.Folder{}, err
	}
	id, err := parseID("folder_id", chi.URLParam(r, "folder_id"))
	if err != nil {
		return t, nil, db.Folder{}, err
	}
	if !f.inProject(id, project) {
		return t, nil, db.Folder{}, errNotFound()
	}
	return t, f, f.byID[id], nil
}

func (a *api) listFolders(w http.ResponseWriter, r *http.Request) {
	q, err := parseList(r, []string{"name", "created_at", "updated_at"}, []orderItem{{Field: "created_at", Desc: true}})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	_, f, project, err := a.loadProject(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var out []folderJSON
	for _, x := range f.projectFolders(project) {
		out = append(out, f.folderView(x))
	}
	sortBy(out, q.Order, func(x folderJSON, field string) string {
		switch field {
		case "name":
			return strings.ToLower(x.Name)
		case "updated_at":
			if x.UpdatedAt != nil {
				return *x.UpdatedAt
			}
		}
		return x.CreatedAt
	})
	writeJSON(w, http.StatusOK, map[string]any{"meta": q.meta(len(out)), "data": nonNilSlice(window(out, q))})
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (a *api) getFolder(w http.ResponseWriter, r *http.Request) {
	_, f, x, err := a.loadFolder(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.folderView(x))
}

func (a *api) createFolder(w http.ResponseWriter, r *http.Request) {
	t, f, project, err := a.loadProject(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Name     *string `json:"name"`
		ParentID *string `json:"parent_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.Name == nil {
		writeErr(w, r, errValidation("name", "required", "name is required"))
		return
	}
	parent := f.projectRootParent(project)
	pid, err := parseOptionalID("parent_id", in.ParentID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if pid != nil && *pid != project { // parent_id = project id means the project's top level
		if !f.inProject(*pid, project) {
			writeErr(w, r, &apiError{Status: http.StatusBadRequest, Code: codeFolderNotFound, Message: "folder not found",
				Invalid: []invalidParam{{Name: "parent_id", Reason: "not exists", Message: "parent_id is not a folder of this project"}}})
			return
		}
		parent = pid
	}
	x, err := a.folders.Create(r.Context(), folder.CreateParams{TenantID: t.ID, ParentID: parent, Name: *in.Name})
	if err != nil {
		writeErr(w, r, folderErr(err))
		return
	}
	if f, err = a.loadForest(r.Context(), t); err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.folderView(x))
}

func (a *api) updateFolder(w http.ResponseWriter, r *http.Request) {
	t, _, x, err := a.loadFolder(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Name *string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.Name != nil {
		if x, err = a.folders.Rename(r.Context(), x, *in.Name); err != nil {
			writeErr(w, r, folderErr(err))
			return
		}
	}
	f, err := a.loadForest(r.Context(), t)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, f.folderView(f.byID[x.ID]))
}

// deleteFolder returns the deleted folder (documented exception) and refuses a non-empty one (D5).
func (a *api) deleteFolder(w http.ResponseWriter, r *http.Request) {
	_, f, x, err := a.loadFolder(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	view := f.folderView(x)
	if _, _, err := a.folders.Delete(r.Context(), x, a.videos, false); err != nil {
		writeErr(w, r, folderErr(err))
		return
	}
	writeData(w, view)
}
