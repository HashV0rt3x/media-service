package admin

import (
	"fmt"
	"hash/fnv"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"media-service/internal/db"
	"media-service/internal/logx"
	adminassets "media-service/web/admin"
)

// ---- navigation ---------------------------------------------------------------------------

// navItem is one sidebar entry. Hiding an entry is cosmetic only: every route enforces its own
// permissions on the server.
type navItem struct {
	Key, Href string
	Icon      string // Lucide line icon (templates/sprite.html)
	Section   string // i18n key of the group heading
	Perm      perm   // shown only with this permission
}

// navGroup is one titled group of the sidebar.
type navGroup struct {
	Section string
	Items   []navItem
}

// groupNav splits the visible entries into their groups, in order.
func groupNav(items []navItem) []navGroup {
	var out []navGroup
	for _, it := range items {
		if n := len(out); n == 0 || out[n-1].Section != it.Section {
			out = append(out, navGroup{Section: it.Section})
		}
		out[len(out)-1].Items = append(out[len(out)-1].Items, it)
	}
	return out
}

var navItems = []navItem{
	{Key: "overview", Href: "/admin/", Icon: "layout-grid", Section: "nav.sec_content", Perm: permViewContent},
	{Key: "videos", Href: "/admin/videos", Icon: "square-play", Section: "nav.sec_content", Perm: permViewContent},
	{Key: "upload", Href: "/admin/upload", Icon: "upload", Section: "nav.sec_content", Perm: permUpload},
	{Key: "tenants", Href: "/admin/tenants", Icon: "building-2", Section: "nav.sec_manage", Perm: permManageTenants},
	{Key: "users", Href: "/admin/users", Icon: "users", Section: "nav.sec_manage", Perm: permManageUsers},
	{Key: "apikeys", Href: "/admin/apikeys", Icon: "key-round", Section: "nav.sec_manage", Perm: permManageKeys},
	{Key: "webhooks", Href: "/admin/webhooks", Icon: "zap", Section: "nav.sec_manage", Perm: permManageWebhooks},
	{Key: "audit", Href: "/admin/audit", Icon: "shield-check", Section: "nav.sec_manage", Perm: permViewAudit},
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

// legacySidebarCookie remembered a collapsed sidebar before Phase 19 (now ui_prefs). It is still
// read for one release, so nobody's sidebar flips open on the upgrade; remove it after that.
const legacySidebarCookie = "admin_sb"

// initials are the avatar letters of a user: the first letters of the first two words of the
// name, or of the e-mail address without a name.
func initials(name, email string) string {
	words := strings.Fields(name)
	if len(words) == 0 {
		words = []string{email}
	}
	var out []rune
	for _, w := range words[:min(len(words), 2)] {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
	}
	return string(out)
}

// avatarTone picks one of the avatar colours (.tone-0 … .tone-5) for an id, the same every time.
func avatarTone(id string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return int(h.Sum32() % 6)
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
