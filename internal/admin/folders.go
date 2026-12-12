package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"media-service/internal/db"
	"media-service/internal/folder"
	"media-service/internal/logx"
)

// Folders are per tenant and nested (max folder.MaxDepth levels). The rules live in
// internal/folder (shared with the compatibility API); these handlers check the folder's tenant
// against the session scope (404 outside) and map rule errors to messages.

const (
	maxEnsurePaths  = 2000
	folderNameUsage = "1–255 characters, no / or \\"
)

// folderMsg maps a folder rule error to its flash message ("" = not a rule error).
func folderMsg(err error) string {
	switch {
	case errors.Is(err, folder.ErrName):
		return "err.folder_name"
	case errors.Is(err, folder.ErrDepth):
		return "err.folder_depth"
	case errors.Is(err, folder.ErrExists):
		return "err.folder_exists"
	case errors.Is(err, folder.ErrCycle):
		return "err.folder_cycle"
	}
	return ""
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

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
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
	f, err := s.folders.Create(r.Context(), folder.CreateParams{TenantID: tenantID, ParentID: parent, Name: r.PostFormValue("name")})
	if msg := folderMsg(err); msg != "" {
		redirect(w, r, back, msg)
		return
	}
	if errors.Is(err, folder.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &tenantID, s.actor(r), "", "folder.create", "folder", f.ID, map[string]any{"name": f.Name, "parent_id": parent}, true)
	redirect(w, r, back, "ok.created")
}

func (s *Server) renameFolder(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	back := folderURL(f.TenantID, &f.ID)
	nf, err := s.folders.Rename(r.Context(), f, r.PostFormValue("name"))
	if msg := folderMsg(err); msg != "" {
		if wantsJSON(r) { // the Finder renames in place
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(langFrom(r.Context()), msg)})
			return
		}
		redirect(w, r, back, msg)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &f.TenantID, s.actor(r), "", "folder.rename", "folder", f.ID, map[string]any{"from": f.Name, "to": nf.Name}, true)
	if wantsJSON(r) {
		writeJSON(w, http.StatusOK, map[string]string{"name": nf.Name})
		return
	}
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
	err := s.folders.Move(r.Context(), f, target)
	if msg := folderMsg(err); msg != "" {
		redirect(w, r, back, msg)
		return
	}
	if errors.Is(err, folder.ErrNotFound) {
		s.notFound(w, r)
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

// deleteFolderPage asks for confirmation (server-side) before a non-empty folder is deleted.
func (s *Server) deleteFolderPage(w http.ResponseWriter, r *http.Request) {
	f, ok := s.folderInScope(r, chi.URLParam(r, "id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	ids, vids, err := s.folders.Contents(r.Context(), f)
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
	ids, vids, err := s.folders.Contents(r.Context(), f)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if (len(ids) > 1 || len(vids) > 0) && r.PostFormValue("confirm") != "1" {
		redirect(w, r, "/admin/folders/"+f.ID+"/delete", "")
		return
	}
	// Videos are soft-deleted like single deletes (events, purge jobs); the folders cascade.
	if _, _, err := s.folders.Delete(r.Context(), f, s.Videos, true); err != nil {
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
	baseDepth, err := s.folders.Depth(r.Context(), base)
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
		if len(parts)+baseDepth > folder.MaxDepth {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "folders nested too deeply (max " + strconv.Itoa(folder.MaxDepth) + ")"})
			return
		}
		for _, raw := range parts {
			name, ok := folder.CleanName(raw)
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
			id, err := s.folders.Ensure(r.Context(), tenantID, parent, name)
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

func (s *Server) internalJSON(w http.ResponseWriter, r *http.Request, err error) {
	logx.From(r.Context()).Error("admin request failed", "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}
