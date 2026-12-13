package admin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"media-service/internal/db"
)

// Per-user UI preferences (admins.ui_prefs, Phase 16). Only the keys below exist; every value is
// validated on the way in and again when read back, unknown keys are rejected, and the stored
// document is capped at maxPrefsBytes (also a DB CHECK). Templates only ever see the typed
// UIPrefs values below, never the stored JSON.

const (
	maxPrefsBytes    = 16 << 10
	maxExpandedFolds = 500
)

var (
	prefViews     = map[string]bool{"list": true, "grid": true, "columns": true, "gallery": true}
	prefSorts     = map[string]bool{"name": true, "duration": true, "size": true, "status": true, "modified": true}
	prefDirs      = map[string]bool{"asc": true, "desc": true}
	prefDensities = map[string]bool{"compact": true, "comfortable": true}
	prefGridSizes = map[string]bool{"s": true, "m": true, "l": true, "xl": true}
)

var errBadPrefs = errors.New("invalid preferences")

// UIPrefs are the effective preferences (defaults filled in).
type UIPrefs struct {
	View     string // list | grid | columns | gallery
	Sort     string // name | duration | size | status | modified
	SortDir  string // asc | desc
	Density  string // compact | comfortable
	GridSize string // s | m | l | xl
	// Expanded holds the folder ids (canonical UUIDs) the user left expanded, oldest first.
	Expanded []string
	// SidebarCollapsed: the desktop sidebar shows icons only (Phase 19).
	SidebarCollapsed bool
}

func defaultPrefs() UIPrefs {
	return UIPrefs{View: "list", Sort: "name", SortDir: "asc", Density: "comfortable", GridSize: "m"}
}

// IsExpanded reports whether folder id is remembered as expanded.
func (p UIPrefs) IsExpanded(id string) bool {
	for _, e := range p.Expanded {
		if e == id {
			return true
		}
	}
	return false
}

// storedPrefs is the JSON document in admins.ui_prefs. Folder ids are stored compactly
// (base64url of the 16 UUID bytes, 22 characters) so that 500 of them fit in 16 KB.
type storedPrefs struct {
	View     string   `json:"view,omitempty"`
	Sort     string   `json:"sort,omitempty"`
	SortDir  string   `json:"sort_dir,omitempty"`
	Density  string   `json:"density,omitempty"`
	GridSize string   `json:"grid_size,omitempty"`
	Expanded []string `json:"expanded_folders,omitempty"`
	// Stored only when true, so a rollback to a release without the key affects only users
	// who collapsed the sidebar (that release rejects the whole document and uses defaults).
	SidebarCollapsed bool `json:"sidebar_collapsed,omitempty"`
}

// prefsUpdate is the request body of POST /admin/account/prefs: any subset of the keys; expand
// and collapse add/remove one folder (the oldest are dropped beyond 500).
type prefsUpdate struct {
	View     *string `json:"view"`
	Sort     *string `json:"sort"`
	SortDir  *string `json:"sort_dir"`
	Density  *string `json:"density"`
	GridSize *string `json:"grid_size"`
	Expand   *string `json:"expand"`
	Collapse *string `json:"collapse"`

	SidebarCollapsed *bool `json:"sidebar_collapsed"`
}

func strictDecode(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errBadPrefs
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // exactly one JSON value
		return errBadPrefs
	}
	return nil
}

func compactUUID(id string) (string, bool) {
	if !validID(id) {
		return "", false
	}
	raw := strings.ReplaceAll(strings.ToLower(id), "-", "")
	var b [16]byte
	for i := 0; i < 16; i++ {
		var v byte
		for _, c := range raw[2*i : 2*i+2] {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= byte(c - '0')
			case c >= 'a' && c <= 'f':
				v |= byte(c-'a') + 10
			default:
				return "", false
			}
		}
		b[i] = v
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), true
}

func expandUUID(s string) (string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 16 || len(s) != 22 {
		return "", false
	}
	const hexdig = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hexdig[v>>4], hexdig[v&0xf])
	}
	return string(out), true
}

// parsePrefs validates a stored document and returns the effective preferences.
func parsePrefs(data []byte) (UIPrefs, error) {
	p := defaultPrefs()
	if len(data) == 0 {
		return p, nil
	}
	if len(data) > maxPrefsBytes {
		return p, errBadPrefs
	}
	var s storedPrefs
	if err := strictDecode(data, &s); err != nil {
		return p, err
	}
	for _, f := range []struct {
		v       string
		allowed map[string]bool
		dst     *string
	}{{s.View, prefViews, &p.View}, {s.Sort, prefSorts, &p.Sort}, {s.SortDir, prefDirs, &p.SortDir},
		{s.Density, prefDensities, &p.Density}, {s.GridSize, prefGridSizes, &p.GridSize}} {
		if f.v == "" {
			continue
		}
		if !f.allowed[f.v] {
			return defaultPrefs(), errBadPrefs
		}
		*f.dst = f.v
	}
	if len(s.Expanded) > maxExpandedFolds {
		return defaultPrefs(), errBadPrefs
	}
	for _, c := range s.Expanded {
		id, ok := expandUUID(c)
		if !ok {
			return defaultPrefs(), errBadPrefs
		}
		p.Expanded = append(p.Expanded, id)
	}
	p.SidebarCollapsed = s.SidebarCollapsed
	return p, nil
}

// encodePrefs is the stored form of p (only values that differ from the defaults).
func encodePrefs(p UIPrefs) ([]byte, error) {
	d := defaultPrefs()
	var s storedPrefs
	pick := func(v, def string) string {
		if v == def {
			return ""
		}
		return v
	}
	s.View, s.Sort, s.SortDir = pick(p.View, d.View), pick(p.Sort, d.Sort), pick(p.SortDir, d.SortDir)
	s.Density, s.GridSize = pick(p.Density, d.Density), pick(p.GridSize, d.GridSize)
	for _, id := range p.Expanded {
		c, ok := compactUUID(id)
		if !ok {
			return nil, errBadPrefs
		}
		s.Expanded = append(s.Expanded, c)
	}
	s.SidebarCollapsed = p.SidebarCollapsed
	b, err := json.Marshal(s)
	if err != nil || len(b) > maxPrefsBytes {
		return nil, errBadPrefs
	}
	return b, nil
}

// applyPrefs validates an update request body and applies it to p.
func applyPrefs(p UIPrefs, body []byte) (UIPrefs, error) {
	var u prefsUpdate
	if len(body) > maxPrefsBytes {
		return p, errBadPrefs
	}
	if err := strictDecode(body, &u); err != nil {
		return p, err
	}
	for _, f := range []struct {
		v       *string
		allowed map[string]bool
		dst     *string
	}{{u.View, prefViews, &p.View}, {u.Sort, prefSorts, &p.Sort}, {u.SortDir, prefDirs, &p.SortDir},
		{u.Density, prefDensities, &p.Density}, {u.GridSize, prefGridSizes, &p.GridSize}} {
		if f.v == nil {
			continue
		}
		if !f.allowed[*f.v] {
			return p, errBadPrefs
		}
		*f.dst = *f.v
	}
	drop := func(id string) {
		out := p.Expanded[:0:0]
		for _, e := range p.Expanded {
			if e != id {
				out = append(out, e)
			}
		}
		p.Expanded = out
	}
	if u.Collapse != nil {
		if !validID(*u.Collapse) {
			return p, errBadPrefs
		}
		drop(strings.ToLower(*u.Collapse))
	}
	if u.Expand != nil {
		if !validID(*u.Expand) {
			return p, errBadPrefs
		}
		id := strings.ToLower(*u.Expand)
		drop(id)
		p.Expanded = append(p.Expanded, id)
		if n := len(p.Expanded); n > maxExpandedFolds {
			p.Expanded = p.Expanded[n-maxExpandedFolds:]
		}
	}
	if u.SidebarCollapsed != nil {
		p.SidebarCollapsed = *u.SidebarCollapsed
	}
	return p, nil
}

// prefsOf returns the session user's preferences (defaults if the stored document is invalid).
func prefsOf(a *db.Admin) UIPrefs {
	if a == nil {
		return defaultPrefs()
	}
	p, err := parsePrefs(a.UiPrefs)
	if err != nil {
		return defaultPrefs()
	}
	return p
}

// savePrefs handles POST /admin/account/prefs (JSON, CSRF header).
func (s *Server) savePrefs(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "json required"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPrefsBytes+1))
	if err != nil || len(body) > maxPrefsBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "too large"})
		return
	}
	// The latest stored value (another tab may have changed it since this session loaded).
	cur, err := s.q.GetAdminUIPrefs(r.Context(), sess.Admin.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	p, err := parsePrefs(cur)
	if err != nil {
		p = defaultPrefs() // never keep an invalid document around
	}
	if p, err = applyPrefs(p, body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid"})
		return
	}
	enc, err := encodePrefs(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid"})
		return
	}
	if err := s.q.SetAdminUIPrefs(r.Context(), db.SetAdminUIPrefsParams{ID: sess.Admin.ID, UiPrefs: enc}); err != nil {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
