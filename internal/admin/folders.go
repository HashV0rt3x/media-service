package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"media-service/internal/db"
	"media-service/internal/logx"
)

// Folders are per tenant and nested (max maxFolderDepth levels). Every handler checks the
// folder's tenant against the session scope (404 outside); the database additionally makes
// cross-tenant parents and video folders impossible (composite foreign keys).

const (
	maxFolderDepth  = 20
	maxEnsurePaths  = 2000
	maxFolderName   = 255
	folderNameUsage = "1–255 characters, no / or \\"
)

// cleanFolderName normalises a folder name typed by a user or taken from a dropped directory:
// trimmed, control characters and slashes replaced, at most 255 characters.
func cleanFolderName(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > maxFolderName {
		s = string([]rune(s)[:maxFolderName])
	}
	s = strings.TrimSpace(s)
	return s, s != "" && s != "." && s != ".."
}

// folderInScope loads a folder visible to the current user.
func (s *Server) folderInScope(r *http.Request, id string) (db.Folder, bool) {
	if !validID(id) {
		return db.Folder{}, false
	}
	f, err := s.q.GetFolder(r.Context(), id)
	if err != nil || !inScope(s.scope(r), f.TenantID) {
		return db.Folder{}, false
	}
	return f, true
}

func folderURL(tenantID string, folderID *string) string {
	v := url.Values{"tenant": {tenantID}}
	if folderID != nil {
		v.Set("folder", *folderID)
	}
	return "/admin/videos?" + v.Encode()
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// depthOf is the number of levels from the root down to folder id (root children: 1).
func (s *Server) depthOf(ctx context.Context, id *string) (int, error) {
	if id == nil {
		return 0, nil
	}
	anc, err := s.q.FolderAncestors(ctx, *id)
	return len(anc), err
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	name, ok := cleanFolderName(r.PostFormValue("name"))
	var parent *string
	var tenantID string
	if pid := r.PostFormValue("parent_id"); pid != "" {
		pf, found := s.folderInScope(r, pid)
		if !found {
			s.notFound(w, r)
			return
		}
		parent, tenantID = &pf.ID, pf.TenantID // the parent decides the tenant
	} else {
		tid, valid := tenantFor(s.scope(r), r.PostFormValue("tenant_id"))
		if !valid {
			s.errorPage(w, r, http.StatusBadRequest, "err.invalid")
			return
		}
		if _, err := s.q.GetTenant(r.Context(), tid); err != nil {
			s.notFound(w, r)
			return
		}
		tenantID = tid
	}
	back := folderURL(tenantID, parent)
	if !ok {
		redirect(w, r, back, "err.folder_name")
		return
	}
	if d, err := s.depthOf(r.Context(), parent); err != nil || d+1 > maxFolderDepth {
		redirect(w, r, back, "err.folder_depth")
		return
	}
	f, err := s.q.CreateFolder(r.Context(), db.CreateFolderParams{TenantID: tenantID, ParentID: parent, Name: name})
	if isUnique(err) {
		redirect(w, r, back, "err.folder_exists")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &tenantID, s.actor(r), "", "folder.create", "folder", f.ID, map[string]any{"name": name, "parent_id": parent}, true)
	redirect(w, r, back, "ok.created")
}

func (s *Server) renameFolder(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	back := folderURL(f.TenantID, &f.ID)
	name, valid := cleanFolderName(r.PostFormValue("name"))
	if !valid {
		redirect(w, r, back, "err.folder_name")
		return
	}
	err := s.q.RenameFolder(r.Context(), db.RenameFolderParams{ID: f.ID, Name: name})
	if isUnique(err) {
		redirect(w, r, back, "err.folder_exists")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &f.TenantID, s.actor(r), "", "folder.rename", "folder", f.ID, map[string]any{"from": f.Name, "to": name}, true)
	redirect(w, r, back, "ok.saved")
}

func (s *Server) moveFolder(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	back := folderURL(f.TenantID, &f.ID)
	var target *string
	if tid := r.PostFormValue("parent_id"); tid != "" {
		t, found := s.folderInScope(r, tid)
		if !found || t.TenantID != f.TenantID { // never into another tenant
			s.notFound(w, r)
			return
		}
		target = &t.ID
	}
	sub, err := s.q.FolderSubtree(r.Context(), f.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	height := 0
	for _, n := range sub {
		if target != nil && n.ID == *target { // into itself or a descendant: a cycle
			redirect(w, r, back, "err.folder_cycle")
			return
		}
		height = max(height, int(n.Depth))
	}
	if d, err := s.depthOf(r.Context(), target); err != nil || d+1+height > maxFolderDepth {
		redirect(w, r, back, "err.folder_depth")
		return
	}
	err = s.q.MoveFolder(r.Context(), db.MoveFolderParams{ID: f.ID, ParentID: target})
	if isUnique(err) {
		redirect(w, r, back, "err.folder_exists")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &f.TenantID, s.actor(r), "", "folder.move", "folder", f.ID, map[string]any{"from": f.ParentID, "to": target}, true)
	redirect(w, r, back, "ok.saved")
}

type folderDeleteView struct {
	Folder  db.Folder
	Crumbs  []db.FolderAncestorsRow
	Folders int
	Videos  int
}

// folderContents counts the folders below f and the videos in f and below.
func (s *Server) folderContents(ctx context.Context, f db.Folder) ([]string, []string, error) {
	sub, err := s.q.FolderSubtree(ctx, f.ID)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(sub))
	for _, n := range sub {
		ids = append(ids, n.ID)
	}
	vids, err := s.q.VideosInFolders(ctx, ids)
	return ids, vids, err
}

// deleteFolderPage asks for confirmation (server-side) before a non-empty folder is deleted.
func (s *Server) deleteFolderPage(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	ids, vids, err := s.folderContents(r.Context(), f)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	crumbs, _ := s.q.FolderAncestors(r.Context(), f.ID)
	pd := s.base(r, "videos", "folders.delete_title")
	pd.Data = folderDeleteView{Folder: f, Crumbs: crumbs, Folders: len(ids) - 1, Videos: len(vids)}
	s.render(w, r, http.StatusOK, "folder_delete", pd)
}

func (s *Server) deleteFolder(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	ids, vids, err := s.folderContents(r.Context(), f)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if (len(ids) > 1 || len(vids) > 0) && r.PostFormValue("confirm") != "1" {
		redirect(w, r, "/admin/folders/"+f.ID+"/delete", "")
		return
	}
	// Videos are soft-deleted like single deletes (events, purge jobs); the folders cascade.
	for _, id := range vids {
		if err := s.Videos.Delete(r.Context(), f.TenantID, id); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if err := s.q.DeleteFolder(r.Context(), f.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &f.TenantID, s.actor(r), "", "folder.delete", "folder", f.ID,
		map[string]any{"name": f.Name, "folders": len(ids), "videos_deleted": len(vids)}, true)
	redirect(w, r, folderURL(f.TenantID, f.ParentID), "ok.deleted")
}

// ensureFolders creates the folder paths of a folder upload (get-or-create, nested below an
// optional base folder) and returns path → folder id. JSON in and out; CSRF via header.
func (s *Server) ensureFolders(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TenantID string   `json:"tenant_id"`
		ParentID string   `json:"parent_id"`
		Paths    []string `json:"paths"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || len(req.Paths) > maxEnsurePaths {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	var base *string
	var tenantID string
	if req.ParentID != "" {
		pf, ok := s.folderInScope(r, req.ParentID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		base, tenantID = &pf.ID, pf.TenantID
	} else {
		tid, ok := tenantFor(s.scope(r), req.TenantID)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tenant required"})
			return
		}
		if _, err := s.q.GetTenant(r.Context(), tid); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		tenantID = tid
	}
	baseDepth, err := s.depthOf(r.Context(), base)
	if err != nil {
		s.internalJSON(w, r, err)
		return
	}
	out := map[string]string{}
	created := 0
	for _, p := range req.Paths {
		parent := base
		var key []string
		parts := strings.Split(p, "/")
		if len(parts)+baseDepth > maxFolderDepth {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "folders nested too deeply (max " + strconv.Itoa(maxFolderDepth) + ")"})
			return
		}
		for _, raw := range parts {
			name, ok := cleanFolderName(raw)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid folder name (" + folderNameUsage + ")"})
				return
			}
			key = append(key, name)
			k := strings.Join(key, "/")
			if id, done := out[k]; done {
				parent = &id
				continue
			}
			id, err := s.ensureFolder(r.Context(), tenantID, parent, name)
			if err != nil {
				s.internalJSON(w, r, err)
				return
			}
			out[k] = id
			created++
			parent = &id
		}
		// the client looks paths up exactly as it sent them
		if raw := strings.Join(key, "/"); raw != p {
			out[p] = out[raw]
		}
	}
	s.auditT(r, &tenantID, s.actor(r), "", "folder.ensure", "folder", "", map[string]any{"parent_id": base, "paths": len(req.Paths)}, true)
	writeJSON(w, http.StatusOK, map[string]any{"folders": out})
}

// ensureFolder is get-or-create; a concurrent creator can make the first attempt see no row
// (statement snapshot), so it retries once.
func (s *Server) ensureFolder(ctx context.Context, tenantID string, parent *string, name string) (string, error) {
	p := db.EnsureFolderParams{TenantID: tenantID, ParentID: parent, Name: name}
	id, err := s.q.EnsureFolder(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		id, err = s.q.EnsureFolder(ctx, p)
	}
	return id, err
}

func (s *Server) internalJSON(w http.ResponseWriter, r *http.Request, err error) {
	logx.From(r.Context()).Error("admin request failed", "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}
