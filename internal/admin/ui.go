package admin

import (
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"media-service/internal/db"
	"media-service/internal/logx"
	adminassets "media-service/web/admin"
)

// ---- navigation ---------------------------------------------------------------------------

// navItem is one sidebar entry. Hiding an entry is cosmetic only: every route enforces its own
// permissions on the server.
type navItem struct {
	Key, Href, Icon string
	Section         string // i18n key of the group heading
}

var navItems = []navItem{
	{Key: "overview", Href: "/admin/", Icon: "overview", Section: "nav.sec_content"},
	{Key: "videos", Href: "/admin/videos", Icon: "videos", Section: "nav.sec_content"},
	{Key: "upload", Href: "/admin/upload", Icon: "upload", Section: "nav.sec_content"},
	{Key: "tenants", Href: "/admin/tenants", Icon: "tenants", Section: "nav.sec_manage"},
	{Key: "apikeys", Href: "/admin/apikeys", Icon: "apikeys", Section: "nav.sec_manage"},
	{Key: "webhooks", Href: "/admin/webhooks", Icon: "webhooks", Section: "nav.sec_manage"},
	{Key: "audit", Href: "/admin/audit", Icon: "audit", Section: "nav.sec_manage"},
}

// ---- icons --------------------------------------------------------------------------------

// icons3d is the set of vendored Fluent Emoji 3D slugs (static/icons3d/<slug>-48|96.webp).
var icons3d = func() map[string]bool {
	m := map[string]bool{}
	entries, _ := fs.ReadDir(adminassets.Static, "static/icons3d")
	for _, e := range entries {
		if slug, ok := strings.CutSuffix(e.Name(), "-48.webp"); ok {
			m[slug] = true
		}
	}
	return m
}()

// lineIcons is the set of symbols in the inline Lucide sprite (templates/sprite.html).
var lineIcons = func() map[string]bool {
	m := map[string]bool{}
	b, _ := fs.ReadFile(adminassets.Templates, "templates/sprite.html")
	for _, sm := range regexp.MustCompile(`<symbol id="i-([a-z0-9-]+)"`).FindAllSubmatch(b, -1) {
		m[string(sm[1])] = true
	}
	return m
}()

// maxIcon3D is the largest CSS size of a 3D icon: the biggest source is 96 px, so anything
// larger would be upscaled on 2x screens.
const maxIcon3D = 48

// icon3d renders a decorative 3D icon at px CSS pixels with explicit width/height (no layout
// shift). srcset with width descriptors lets the browser pick the smallest source that is at
// least px × devicePixelRatio (24 px → 48 px file on 2x screens, 40–48 px → 96 px), so icons are
// only ever downscaled. lazy defers loading for icons below the fold. Unknown slugs and sizes
// above maxIcon3D render nothing.
func icon3d(slug string, px int, lazy bool) template.HTML {
	if !icons3d[slug] || px <= 0 || px > maxIcon3D {
		return ""
	}
	base := "/admin/static/icons3d/" + slug
	v := "?v=" + adminassets.Version
	loading := ""
	if lazy {
		loading = ` loading="lazy"`
	}
	// #nosec G203 -- slug is checked against the vendored file set, px is a bounded int.
	return template.HTML(fmt.Sprintf(`<img class="i3d" src="%[1]s-48.webp%[2]s" srcset="%[1]s-48.webp%[2]s 48w, %[1]s-96.webp%[2]s 96w" sizes="%[3]dpx" width="%[3]d" height="%[3]d" alt="" decoding="async"%[4]s>`,
		base, v, px, loading))
}

// icon renders a decorative line icon from the inline sprite. Icon-only buttons must carry
// an aria-label themselves.
func icon(name string) template.HTML {
	if !lineIcons[name] {
		return ""
	}
	// #nosec G203 -- name is checked against the sprite's symbol ids.
	return template.HTML(`<svg class="i" aria-hidden="true" focusable="false"><use href="#i-` + name + `"></use></svg>`)
}

// ---- theme and sidebar --------------------------------------------------------------------

var themes = map[string]bool{"system": true, "light": true, "dark": true}

// sidebarCookie remembers a collapsed desktop sidebar (a UI preference, not security data).
const sidebarCookie = "admin_sb"

// ---- design preview (dev only) -------------------------------------------------------------

// palettes are the colour options compared on /admin/_design. The page and the palette cookie
// exist only when Config.DesignPreview is on (ADMIN_DESIGN_PREVIEW, local dev).
var palettes = []string{"a", "b", "c"}

const paletteCookie = "admin_palette"

func validPalette(p string) bool {
	for _, v := range palettes {
		if v == p {
			return true
		}
	}
	return false
}

var designNav = navItem{Key: "design", Href: "/admin/_design", Icon: "design", Section: "nav.sec_manage"}

type designView struct {
	Ov       overviewView
	Videos   []db.AdminSearchVideosRow
	Palettes []string
	Themes   []string
	Current  string
}

// designPage shows the same Overview + Videos content in every palette, light and dark.
// Only registered when DesignPreview is on; in Part 2 it is restricted to platform_admin.
func (s *Server) designPage(w http.ResponseWriter, r *http.Request) {
	ov, err := s.overviewData(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	vs, err := s.q.AdminSearchVideos(r.Context(), db.AdminSearchVideosParams{Lim: 5})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "design", "design.title")
	pd.Data = designView{Ov: ov, Videos: vs, Palettes: palettes, Themes: []string{"light", "dark"}, Current: pd.Palette}
	s.render(w, r, http.StatusOK, "design", pd)
}

// setPalette applies a palette (or "" = the current placeholder) to the whole panel for this
// browser, so each option can be judged on every page.
func (s *Server) setPalette(w http.ResponseWriter, r *http.Request) {
	p := r.PostFormValue("palette")
	if p != "" && !validPalette(p) {
		http.Error(w, "invalid palette", http.StatusBadRequest)
		return
	}
	c := &http.Cookie{Name: paletteCookie, Value: p, Path: "/admin", MaxAge: 30 * 24 * 3600, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if p == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, "/admin/_design", http.StatusSeeOther)
}

func themeOf(a *db.Admin) string {
	if a != nil && themes[a.Theme] {
		return a.Theme
	}
	return "system"
}

// setTheme stores the user's theme. The toggle posts with fetch (204) or as a plain form
// (redirect back) when JavaScript is off.
func (s *Server) setTheme(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	theme := r.PostFormValue("theme")
	if !themes[theme] {
		http.Error(w, "invalid theme", http.StatusBadRequest)
		return
	}
	if err := s.q.SetAdminTheme(r.Context(), db.SetAdminThemeParams{ID: sess.Admin.ID, Theme: theme}); err != nil {
		logx.From(r.Context()).Error("admin set theme", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if r.Header.Get("X-Requested-With") == "fetch" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	back := "/admin/"
	if ref, err := urlParse(r.Referer()); err == nil && ref.Host == r.Host {
		back = safeNext(ref.RequestURI())
	}
	http.Redirect(w, r, back, http.StatusSeeOther) // #nosec G710 -- safeNext allows only local /admin paths
}
