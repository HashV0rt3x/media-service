package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/folder"
	"media-service/internal/logx"
	"media-service/internal/video"
)

// The Finder list of the Videos page (Phase 16): folders and videos in one tree, folders first,
// sorted by the user's choice, 200 videos per page (the next page loads when its placeholder row
// scrolls into view). Expanded folders are remembered per user (ui_prefs) and rendered expanded
// on the server, so a reload shows the same tree without flicker.

const (
	finderPage      = 200  // videos per page
	finderMaxRows   = 2000 // rows rendered at once when restoring expanded folders
	finderMaxLevels = 20   // folder.MaxDepth
)

// finderRow is one row of the tree: a folder, a video or the "load more" placeholder.
type finderRow struct {
	Kind     string // folder | video | more
	Level    int    // aria-level, 1 = top
	Parent   string // folder id of the parent row ("" = top level)
	Folder   *db.FinderFoldersRow
	Video    *db.FinderVideosRow
	Poster   string   // signed, short-lived poster URL (same origin) or ""
	Mosaic   []string // folder cards (grid, gallery): posters of up to four of its videos
	Sprite   string   // hover-preview frame sheet (signed, like the poster) or ""
	SpriteN  int      // frames in Sprite
	Expanded bool
	MoreURL  string
}

// ChildrenURL loads the contents of a folder row one level deeper (expanding it).
func (r finderRow) ChildrenURL() string {
	if r.Folder == nil {
		return ""
	}
	return "/admin/videos/rows?" + url.Values{"folder": {r.Folder.ID}, "level": {strconv.Itoa(r.Level + 1)}}.Encode()
}

// MosaicPad: empty tiles that complete a folder card's 2x2 mosaic (one poster fills the card).
func (r finderRow) MosaicPad() []int {
	if n := len(r.Mosaic); n > 1 && n < 4 {
		return make([]int, 4-n)
	}
	return nil
}

// HasChildren: an empty folder gets no expand triangle.
func (r finderRow) HasChildren() bool {
	return r.Folder != nil && r.Folder.VideoCount+r.Folder.FolderCount > 0
}

type videosView struct {
	Tenants  []db.AdminTenantStatsRow
	F        videoFilter
	Statuses []string
	// Folder browsing (one tenant, no search filters): current folder and its path.
	Browsing   bool
	Folder     *db.Folder
	Crumbs     []db.FolderAncestorsRow
	TenantName string
	TenantID   string // the tenant of the list ("" = search across tenants)
	Rows       []finderRow
	Prefs      UIPrefs
	CanEdit    bool
	CanUpload  bool
	CanLinks   bool
	Empty      bool
	MoveTo     []db.FolderPathsRow // destinations of the move dialog (one tenant)
}

// Grid: poster cards; Gallery: a large preview above a strip of posters (Phase 17). Every other
// view is the tree list.
func (v videosView) Grid() bool    { return v.Prefs.View == "grid" }
func (v videosView) Gallery() bool { return v.Prefs.View == "gallery" }
func (v videosView) Columns() bool { return v.Prefs.View == "columns" }

// Cards: grid and gallery render rows as cards (no tree, no columns).
func (v videosView) Cards() bool { return v.Grid() || v.Gallery() }

// Parents is the breadcrumb above the heading: the path without the current folder (the heading).
func (v videosView) Parents() []db.FolderAncestorsRow {
	if len(v.Crumbs) == 0 {
		return nil
	}
	return v.Crumbs[:len(v.Crumbs)-1]
}

// GridSizes are the card sizes of the grid view, smallest first (the slider's steps).
func (v videosView) GridSizes() []string { return []string{"s", "m", "l", "xl"} }

// GridStep is the slider position of the remembered card size.
func (v videosView) GridStep() int {
	for i, s := range v.GridSizes() {
		if s == v.Prefs.GridSize {
			return i
		}
	}
	return 1
}

// FirstVideo is the video the gallery shows first.
func (v videosView) FirstVideo() *db.FinderVideosRow {
	for _, r := range v.Rows {
		if r.Video != nil {
			return r.Video
		}
	}
	return nil
}

// SortCols are the sortable columns of the list header, in display order.
func (v videosView) SortCols() []string {
	return []string{"name", "duration", "size", "status", "modified"}
}

type videoFilter struct {
	Tenant, Folder, Status, Q, From, To string
	Deleted                             bool
}

// searching: any filter beyond tenant/folder turns browsing into a flat search.
func (f videoFilter) searching() bool {
	return f.Status != "" || f.Q != "" || f.From != "" || f.To != "" || f.Deleted
}

func (f videoFilter) values() url.Values {
	v := url.Values{}
	for k, val := range map[string]string{"tenant": f.Tenant, "folder": f.Folder, "status": f.Status, "q": f.Q, "from": f.From, "to": f.To} {
		if val != "" {
			v.Set(k, val)
		}
	}
	if f.Deleted {
		v.Set("deleted", "1")
	}
	return v
}

// parseDate reads a date filter ("2026-12-14") as the start of that day in the panel's time zone,
// the zone every time on the page is shown in; the server's own zone (often UTC) plays no part.
func parseDate(s string) *time.Time {
	t, err := time.ParseInLocation("2006-01-02", s, displayLoc)
	if err != nil {
		return nil
	}
	return &t
}

// finderLister builds rows for one request.
type finderLister struct {
	s     *Server
	ctx   context.Context
	prefs UIPrefs
	f     videoFilter
	exp   time.Time // poster link expiry (bucketed: the same URL for an hour, cacheable)
	rows  []finderRow
	// locked: tenants with the HLS origin lock on, whose poster and frame links are locked
	// (ADR 0018); nil = could not be read, every link locked (same-origin pages load those too).
	locked map[string]bool
}

func (s *Server) newLister(r *http.Request, f videoFilter) *finderLister {
	sess, _ := sessionFrom(r.Context())
	var a *db.Admin
	if sess != nil {
		a = &sess.Admin
	}
	l := &finderLister{s: s, ctx: r.Context(), prefs: prefsOf(a), f: f, exp: s.Now().Truncate(time.Hour).Add(2 * time.Hour)}
	if ids, err := s.q.LockedTenantIDs(r.Context()); err != nil {
		logx.From(r.Context()).Error("finder: read the HLS origin locks", "err", err)
	} else {
		l.locked = make(map[string]bool, len(ids))
		for _, id := range ids {
			l.locked[id] = true
		}
	}
	return l
}

// prefix is the link prefix of a video of tenantID for this listing.
func (l *finderLister) prefix(videoID, tenantID string) string {
	return l.s.Links.PrefixFor(videoID, l.exp, auth.PageLinkMode(l.locked == nil || l.locked[tenantID]))
}

func (l *finderLister) poster(v *db.FinderVideosRow) string {
	if !v.HasPoster || v.DeletedAt != nil || v.Status != string(video.StatusReady) {
		return ""
	}
	return l.prefix(v.ID, v.TenantID) + "/poster.jpg"
}

func (l *finderLister) videoParams(tenantID string, folderID *string, inFolder bool, offset int) db.FinderVideosParams {
	off := int32(min(max(offset, 0), 1_000_000)) // #nosec G115 -- clamped to [0, 1e6]
	p := db.FinderVideosParams{Lim: finderPage + 1, Off: off, IncludeDeleted: l.f.Deleted, InFolder: inFolder,
		FolderID: folderID, Sort: l.prefs.Sort, Dir: l.prefs.SortDir}
	if tenantID != "" {
		p.TenantID = &tenantID
	}
	for _, st := range video.AllStatuses {
		if string(st) == l.f.Status {
			p.Status = &l.f.Status
		}
	}
	if l.f.Q != "" && len(l.f.Q) <= 100 {
		p.Q = &l.f.Q
	}
	if t := parseDate(l.f.From); t != nil {
		p.Since = t
	}
	if t := parseDate(l.f.To); t != nil {
		end := t.Add(24 * time.Hour)
		p.Until = &end
	}
	return p
}

// videos appends one page of videos (and a "more" row when there are more).
func (l *finderLister) videos(tenantID string, folderID *string, inFolder bool, level, offset int, parent string) error {
	vs, err := l.s.q.FinderVideos(l.ctx, l.videoParams(tenantID, folderID, inFolder, offset))
	if err != nil {
		return err
	}
	more := len(vs) > finderPage
	if more {
		vs = vs[:finderPage]
	}
	for i := range vs {
		v := &vs[i]
		row := finderRow{Kind: "video", Level: level, Parent: parent, Video: v, Poster: l.poster(v)}
		if v.SpriteCount > 0 && v.DeletedAt == nil && v.Status == string(video.StatusReady) {
			row.Sprite = l.prefix(v.ID, v.TenantID) + "/sprites/" + strconv.Itoa(int(v.Version)) + "/sprite.jpg"
			row.SpriteN = int(v.SpriteCount)
		}
		l.rows = append(l.rows, row)
	}
	if more {
		q := l.f.values()
		q.Del("folder")
		if inFolder {
			q.Set("tenant", tenantID)
			if folderID != nil {
				q.Set("folder", *folderID)
			}
			q.Set("in", "1")
		}
		q.Set("level", strconv.Itoa(level))
		q.Set("offset", strconv.Itoa(offset+finderPage))
		l.rows = append(l.rows, finderRow{Kind: "more", Level: level, Parent: parent, MoreURL: "/admin/videos/rows?" + q.Encode()})
	}
	return nil
}

// folder appends the contents of a folder (nil = tenant root) at level: sub-folders first, then
// the first page of videos. Sub-folders the user left expanded are filled in recursively.
func (l *finderLister) folder(tenantID string, folderID *string, level int) error {
	parent := ""
	if folderID != nil {
		parent = *folderID
	}
	fs, err := l.s.q.FinderFolders(l.ctx, db.FinderFoldersParams{TenantID: tenantID, ParentID: folderID, Sort: l.prefs.Sort, Dir: l.prefs.SortDir})
	if err != nil {
		return err
	}
	for i := range fs {
		f := &fs[i]
		open := l.prefs.View == "list" && l.prefs.IsExpanded(f.ID) && level < finderMaxLevels && len(l.rows) < finderMaxRows
		l.rows = append(l.rows, finderRow{Kind: "folder", Level: level, Parent: parent, Folder: f, Expanded: open})
		if open {
			if err := l.folder(tenantID, &f.ID, level+1); err != nil {
				return err
			}
		}
	}
	return l.videos(tenantID, folderID, true, level, 0, parent)
}

// mosaics fills in the poster mosaic of the folder rows (card views only): one query for all.
func (l *finderLister) mosaics(tenantID string) error {
	if l.prefs.View != "grid" && l.prefs.View != "gallery" || tenantID == "" {
		return nil
	}
	at := map[string]int{}
	var ids []string
	for i, r := range l.rows {
		if r.Folder != nil {
			at[r.Folder.ID] = i
			ids = append(ids, r.Folder.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ms, err := l.s.q.FolderMosaics(l.ctx, db.FolderMosaicsParams{FolderIds: ids, TenantID: tenantID})
	if err != nil {
		return err
	}
	for _, m := range ms {
		if i, ok := at[m.FolderID]; ok {
			l.rows[i].Mosaic = append(l.rows[i].Mosaic, l.prefix(m.VideoID, tenantID)+"/poster.jpg")
		}
	}
	return nil
}

func (s *Server) parseFilter(r *http.Request) videoFilter {
	qv := r.URL.Query()
	f := videoFilter{Tenant: qv.Get("tenant"), Folder: qv.Get("folder"), Status: qv.Get("status"), Q: strings.TrimSpace(qv.Get("q")),
		From: qv.Get("from"), To: qv.Get("to"), Deleted: qv.Get("deleted") == "1"}
	if scope := s.scope(r); scope != nil {
		f.Tenant = *scope // the tenant filter of a tenant user is always their own tenant
	}
	return f
}

func (s *Server) finderView(r *http.Request, f videoFilter) (videosView, *db.Folder, bool, error) {
	v := videosView{F: f}
	var fd *db.Folder
	if f.Folder != "" {
		got, ok := s.folderInScope(r, f.Folder)
		if !ok {
			return v, nil, false, nil
		}
		fd, f.Tenant = &got, got.TenantID
		v.F = f
	}
	a := s.actor(r)
	v.CanEdit, v.CanUpload, v.CanLinks = can(a, permEditContent), can(a, permUpload), can(a, permTestLinks)
	l := s.newLister(r, f)
	v.Prefs = l.prefs
	ctx := r.Context()
	var err error
	switch {
	case validID(f.Tenant) && !f.searching(): // browse one folder (or the root) of one tenant
		v.Browsing, v.Folder, v.TenantID = true, fd, f.Tenant
		var id *string
		if fd != nil {
			id = &fd.ID
			if v.Crumbs, err = s.q.FolderAncestors(ctx, fd.ID); err != nil {
				return v, nil, true, err
			}
		}
		if err = l.folder(f.Tenant, id, 1); err != nil {
			return v, nil, true, err
		}
		if err = l.mosaics(f.Tenant); err != nil {
			return v, nil, true, err
		}
		if t, err := s.q.GetTenant(ctx, f.Tenant); err == nil {
			v.TenantName = t.Name
		}
	default: // search: videos only, flat
		tid := ""
		if validID(f.Tenant) {
			tid, v.TenantID = f.Tenant, f.Tenant
			if t, err := s.q.GetTenant(ctx, f.Tenant); err == nil {
				v.TenantName = t.Name // the header names the one tenant searched (always a tenant user's own)
			}
		}
		var id *string
		if fd != nil {
			id = &fd.ID
		}
		if err = l.videos(tid, id, fd != nil, 1, 0, ""); err != nil {
			return v, nil, true, err
		}
	}
	v.Rows = l.rows
	v.Empty = len(l.rows) == 0
	return v, fd, true, nil
}

func (s *Server) videosPage(w http.ResponseWriter, r *http.Request) {
	f := s.parseFilter(r)
	v, _, ok, err := s.finderView(r, f)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !ok {
		s.notFound(w, r)
		return
	}
	for _, st := range video.AllStatuses {
		v.Statuses = append(v.Statuses, string(st))
	}
	if v.Tenants, err = s.q.AdminTenantStats(r.Context(), s.scope(r)); err != nil {
		s.internal(w, r, err)
		return
	}
	if v.CanEdit && v.TenantID != "" {
		if v.MoveTo, err = s.q.FolderPaths(r.Context(), v.TenantID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	pd := s.base(r, "videos", "nav.videos")
	pd.Data = v
	s.render(w, r, http.StatusOK, "videos", pd)
}

// finderRows answers GET /admin/videos/rows: the rows of one folder (expanding it: offset 0 adds
// its sub-folders) or the next page of a list (offset > 0). Rows only, for htmx.
func (s *Server) finderRows(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	f := s.parseFilter(r)
	level, _ := strconv.Atoi(qv.Get("level"))
	offset, _ := strconv.Atoi(qv.Get("offset"))
	if level < 1 || level > finderMaxLevels+1 || offset < 0 || offset > 1_000_000 || offset%finderPage != 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	l := s.newLister(r, f)
	var fid *string
	parent := ""
	tenantID := ""
	if f.Folder != "" {
		fd, ok := s.folderInScope(r, f.Folder)
		if !ok {
			s.notFound(w, r)
			return
		}
		fid, parent, tenantID = &fd.ID, fd.ID, fd.TenantID
	} else if validID(f.Tenant) {
		tenantID = f.Tenant
	}
	inFolder := qv.Get("in") == "1" || f.Folder != ""
	var err error
	switch {
	case inFolder && tenantID == "":
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	case inFolder && offset == 0:
		if err = l.folder(tenantID, fid, level); err == nil {
			err = l.mosaics(tenantID)
		}
	default:
		err = l.videos(tenantID, fid, inFolder, level, offset, parent)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	a := s.actor(r)
	pd := s.base(r, "videos", "nav.videos")
	pd.Data = videosView{Rows: l.rows, Prefs: l.prefs, TenantID: tenantID, Browsing: !f.searching(),
		CanEdit: can(a, permEditContent), CanUpload: can(a, permUpload), CanLinks: can(a, permTestLinks)}
	s.renderPartial(w, "videos", "finder-rows", pd)
}

// renderPartial renders one named template of a page (htmx fragments).
func (s *Server) renderPartial(w http.ResponseWriter, page, name string, pd pageData) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}
	tc, err := t.Clone()
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tc.Funcs(funcsFor(pd.Lang)).ExecuteTemplate(w, name, pd); err != nil {
		s.Log.Error("admin partial render", "page", page, "name", name, "err", err)
	}
}

// ---- bulk actions -----------------------------------------------------------------------------

type itemsRequest struct {
	VideoIDs  []string `json:"video_ids"`
	FolderIDs []string `json:"folder_ids"`
	Target    *string  `json:"target"`    // move: folder id, "" = top level of tenant_id
	TenantID  string   `json:"tenant_id"` // move to the top level: whose
}

const maxBulkItems = 1000

type itemError struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

func (s *Server) decodeItems(w http.ResponseWriter, r *http.Request) (itemsRequest, bool) {
	var req itemsRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || len(req.VideoIDs)+len(req.FolderIDs) == 0 || len(req.VideoIDs)+len(req.FolderIDs) > maxBulkItems {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(langFrom(r.Context()), "err.invalid")})
		return req, false
	}
	for _, id := range append(append([]string{}, req.VideoIDs...), req.FolderIDs...) {
		if !validID(id) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(langFrom(r.Context()), "err.invalid")})
			return req, false
		}
	}
	return req, true
}

// moveItems moves videos and folders into one folder (or the top level) of their tenant. Every
// item is checked first (scope, same tenant, no folder into itself or below itself); nothing
// moves when one check fails.
func (s *Server) moveItems(w http.ResponseWriter, r *http.Request) {
	req, ok := s.decodeItems(w, r)
	if !ok || req.Target == nil {
		if ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(langFrom(r.Context()), "err.invalid")})
		}
		return
	}
	lang := langFrom(r.Context())
	scope := s.scope(r)
	var target *db.Folder
	tenantID := req.TenantID
	if *req.Target != "" {
		t, found := s.folderInScope(r, *req.Target)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found")})
			return
		}
		target, tenantID = &t, t.TenantID
	} else if !validID(tenantID) || !inScope(scope, tenantID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found")})
		return
	}
	// check everything first
	folders := make([]db.Folder, 0, len(req.FolderIDs))
	for _, id := range req.FolderIDs {
		f, found := s.folderInScope(r, id)
		if !found || f.TenantID != tenantID {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found"), "id": id})
			return
		}
		if target != nil {
			sub, err := s.q.FolderSubtree(r.Context(), f.ID)
			if err != nil {
				s.internal(w, r, err)
				return
			}
			for _, n := range sub {
				if n.ID == target.ID {
					writeJSON(w, http.StatusConflict, map[string]string{"error": tr(lang, "err.folder_cycle"), "id": id})
					return
				}
			}
		}
		folders = append(folders, f)
	}
	for _, id := range req.VideoIDs {
		v, err := s.Videos.GetAny(r.Context(), id)
		if err != nil || v.TenantID != tenantID || !inScope(scope, v.TenantID) || v.DeletedAt != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found"), "id": id})
			return
		}
	}
	var to *string
	if target != nil {
		to = &target.ID
	}
	var errs []itemError
	moved := 0
	for _, f := range folders {
		if f.ParentID != nil && to != nil && *f.ParentID == *to || f.ParentID == nil && to == nil {
			continue // already there
		}
		err := s.folders.Move(r.Context(), f, to)
		if msg := folderMsg(err); msg != "" {
			errs = append(errs, itemError{ID: f.ID, Error: tr(lang, msg)})
			continue
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		moved++
		s.auditT(r, &f.TenantID, s.actor(r), "", "folder.move", "folder", f.ID, map[string]any{"from": f.ParentID, "to": to}, true)
	}
	for _, id := range req.VideoIDs {
		v, err := s.Videos.Move(r.Context(), tenantID, id, to)
		if errors.Is(err, video.ErrInvalidArgument) || errors.Is(err, video.ErrNotFound) {
			errs = append(errs, itemError{ID: id, Error: tr(lang, "err.not_found")})
			continue
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		moved++
		s.auditT(r, &tenantID, s.actor(r), "", "video.move", "video", id, map[string]any{"title": v.Title, "to": to}, true)
	}
	status := http.StatusOK
	if len(errs) > 0 {
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]any{"moved": moved, "errors": errs})
}

// deleteItems deletes videos (soft, like single deletes) and folders with everything in them.
// The browser asks for confirmation first (with the counts).
func (s *Server) deleteItems(w http.ResponseWriter, r *http.Request) {
	req, ok := s.decodeItems(w, r)
	if !ok {
		return
	}
	lang := langFrom(r.Context())
	scope := s.scope(r)
	folders := make([]db.Folder, 0, len(req.FolderIDs))
	for _, id := range req.FolderIDs {
		f, found := s.folderInScope(r, id)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found"), "id": id})
			return
		}
		folders = append(folders, f)
	}
	videos := make([]db.Video, 0, len(req.VideoIDs))
	for _, id := range req.VideoIDs {
		v, err := s.Videos.GetAny(r.Context(), id)
		if err != nil || !inScope(scope, v.TenantID) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found"), "id": id})
			return
		}
		videos = append(videos, v)
	}
	deleted := 0
	for _, v := range videos {
		if v.DeletedAt != nil {
			continue
		}
		err := s.Videos.Delete(r.Context(), v.TenantID, v.ID)
		if errors.Is(err, video.ErrNotFound) || errors.Is(err, video.ErrDeleted) {
			continue // inside a folder deleted in the same request, or already gone
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		deleted++
		s.auditT(r, &v.TenantID, s.actor(r), "", "video.delete", "video", v.ID, map[string]any{"title": v.Title}, true)
	}
	for _, f := range folders {
		nf, nv, err := s.folders.Delete(r.Context(), f, s.Videos, true)
		if errors.Is(err, folder.ErrNotFound) {
			continue // inside another deleted folder
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		deleted++
		s.auditT(r, &f.TenantID, s.actor(r), "", "folder.delete", "folder", f.ID, map[string]any{"name": f.Name, "folders": nf, "videos_deleted": nv}, true)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

// renameVideo changes a video's title (Finder "rename"). JSON or form; answers JSON.
func (s *Server) renameVideo(w http.ResponseWriter, r *http.Request) {
	lang := langFrom(r.Context())
	v, err := s.Videos.GetAny(r.Context(), chi.URLParam(r, "id"))
	if err != nil || !inScope(s.scope(r), v.TenantID) || v.DeletedAt != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(lang, "err.not_found")})
		return
	}
	title := strings.TrimSpace(r.PostFormValue("name"))
	nv, err := s.Videos.UpdateDetails(r.Context(), v.TenantID, v.ID, video.DetailsPatch{Title: &title})
	if errors.Is(err, video.ErrInvalidArgument) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(lang, "err.invalid")})
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &v.TenantID, s.actor(r), "", "video.rename", "video", v.ID, map[string]any{"from": v.Title, "to": nv.Title}, true)
	writeJSON(w, http.StatusOK, map[string]string{"title": nv.Title})
}

// quickLook is the Space preview of the Finder: a player for a ready video, otherwise its poster
// or status. Partial HTML for the quick-look dialog.
func (s *Server) quickLook(w http.ResponseWriter, r *http.Request) {
	v, err := s.Videos.GetAny(r.Context(), chi.URLParam(r, "id"))
	if err != nil || !inScope(s.scope(r), v.TenantID) {
		s.notFound(w, r)
		return
	}
	data := map[string]any{"Video": v}
	if v.Status == string(video.StatusReady) && v.DeletedAt == nil {
		link := s.previewLinkFor(r.Context(), v.ID, v.TenantID)
		data["HLSPath"], data["ExpiresIn"] = link.Prefix+"/master.m3u8", link.ExpiresIn
		if v.HasPoster {
			data["PosterPath"] = link.Prefix + "/poster.jpg"
		}
		if sess, ok := sessionFrom(r.Context()); ok {
			data["Viewer"] = "admin:" + sess.Admin.Email
		}
	}
	name := "quicklook"
	switch r.URL.Query().Get("panel") {
	case "gallery": // the stage of the gallery view: player + details
		name = "gallery-stage"
	case "column": // the last column of the columns view: poster + details
		name = "column-preview"
	}
	if name != "quicklook" {
		langs, err := s.videoLanguages(r.Context(), v.ID)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		data["Langs"] = langs
	}
	pd := s.base(r, "videos", "nav.videos")
	pd.Data = data
	s.renderPartial(w, "videos", name, pd)
}

// videoLanguages: the languages of a video's ready audio and its subtitle tracks, sorted.
func (s *Server) videoLanguages(ctx context.Context, id string) ([]string, error) {
	seen := map[string]bool{}
	as, err := s.q.ListAudioTracks(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, a := range as {
		if a.Status == "ready" && a.Language != "und" {
			seen[a.Language] = true
		}
	}
	ss, err := s.q.ListSubtitleTracks(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, t := range ss {
		if t.Language != "und" {
			seen[t.Language] = true
		}
	}
	out := make([]string, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	slices.Sort(out)
	return out, nil
}
