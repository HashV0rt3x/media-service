package admin

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/folder"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/queue"
	"media-service/internal/ratelimit"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/uploadactivity"
	"media-service/internal/video"
	"media-service/internal/webhook"
	adminassets "media-service/web/admin"
)

// Config tunes the admin UI.
type Config struct {
	SessionIdle     time.Duration // idle timeout (default 30 min)
	SessionMax      time.Duration // absolute lifetime (default 12 h)
	Require2FA      bool          // admins without TOTP can only reach the account page
	LockoutFailures int           // failed logins before the account is locked (default 5)
	LockoutDuration time.Duration // default 15 min
	GrafanaURL      string        // link target for dashboards
	Issuer          string        // names the accounts in authenticator apps (TOTP_ISSUER, never the brand)
	TokenSecret     string        // key material for login CSRF (derived, not used directly)
	PublicURL       string        // external base URL for invite links (PUBLIC_BASE_URL)
	InviteTTL       time.Duration // invite link lifetime (default 48 h)
	UploadChunkMB   int           // tus chunk size for browser uploads (UPLOAD_CHUNK_MB, default 32)
	BrandName       string        // name shown by the panel (BRAND_NAME, default "Oqim")
	BrandLogoFile   string        // optional SVG/PNG/WebP logo (BRAND_LOGO_FILE); embedded default otherwise
	BrandIconFile   string        // optional SVG/PNG/WebP favicon (BRAND_ICON_FILE)
}

// Deps are the admin UI's dependencies.
type Deps struct {
	Config             Config
	Pool               *pgxpool.Pool
	Videos             *video.Service
	Store              storage.Storage
	Sealer             *webhook.Sealer
	Signer             *auth.Signer
	Links              *auth.SecureLinker
	Queue              queue.Queue
	Tracks             *tracks.Service
	WebhookMaxAttempts int
	Log                *slog.Logger
	Now                func() time.Time
	// Uploads tracks in-flight upload bodies of admin-issued upload tokens (shared with the
	// tus handler): progress feeds the session keepalive, Revoke stops them. May be nil.
	Uploads *uploadactivity.Registry
	// PageLinks mints the previews' short-lived HLS links and limits their refresh (Phase 18),
	// shared with the other hosts; nil: one with the defaults.
	PageLinks *playlink.Minter
}

// Server serves /admin.
type Server struct {
	Deps
	q          *db.Queries
	folders    *folder.Service
	csrfKey    []byte
	loginLimit *ratelimit.Limiter
	linkLimit  *ratelimit.Limiter // test-link generation per user
	pages      map[string]*template.Template
	brand      *brand
}

// New builds the admin server.
func New(d Deps) (*Server, error) {
	c := &d.Config
	if c.SessionIdle <= 0 {
		c.SessionIdle = 30 * time.Minute
	}
	if c.SessionMax <= 0 {
		c.SessionMax = 12 * time.Hour
	}
	if c.LockoutFailures <= 0 {
		c.LockoutFailures = 5
	}
	if c.LockoutDuration <= 0 {
		c.LockoutDuration = 15 * time.Minute
	}
	if c.UploadChunkMB <= 0 {
		c.UploadChunkMB = 32
	}
	if c.Issuer == "" {
		c.Issuer = "media-service"
	}
	if c.InviteTTL <= 0 {
		c.InviteTTL = 48 * time.Hour
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if len(c.TokenSecret) < 32 {
		return nil, fmt.Errorf("admin: token secret too short")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.PageLinks == nil {
		d.PageLinks = playlink.New(playlink.Config{Links: d.Links, Now: d.Now})
	}
	m := hmac.New(sha256.New, []byte(c.TokenSecret))
	m.Write([]byte("admin-login-csrf"))
	s := &Server{
		Deps:    d,
		q:       db.New(d.Pool),
		folders: folder.New(d.Pool),
		csrfKey: m.Sum(nil),
		// 10 login attempts per IP, refilling one every 90 s.
		loginLimit: ratelimit.New(1.0/90, 10),
		// 20 test links in a row per user, then one every 6 s (each one is an audit entry).
		linkLimit: ratelimit.New(1.0/6, 20),
	}
	pages, err := parsePages()
	if err != nil {
		return nil, err
	}
	s.pages = pages
	if s.brand, err = loadBrand(c.BrandName, c.BrandLogoFile, c.BrandIconFile); err != nil {
		return nil, fmt.Errorf("admin: %w", err)
	}
	return s, nil
}

// Handler returns the router for /admin (mount with http.StripPrefix-free chi.Mount).
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(securityHeaders, s.withLang, s.loadSession, limitBody)

	static, _ := fs.Sub(adminassets.Static, "static")
	r.Get("/static/*", http.StripPrefix("/admin/static/", staticHandler(static)).ServeHTTP)
	r.Get("/brand/logo", s.brandFile(func(b *brand) brandAsset { return b.logo }))
	r.Get("/brand/icon", s.brandFile(func(b *brand) brandAsset { return b.icon }))
	r.Get("/lang", s.setLang)

	// Login flow: anonymous (pre-session CSRF) and MFA-pending sessions.
	r.Get("/login", s.loginPage)
	r.Post("/login", s.loginSubmit)
	r.Get("/login/totp", s.totpPage)
	r.Post("/login/totp", s.totpSubmit)
	r.Post("/login/cancel", s.totpCancel)
	// Invite acceptance (anonymous; the token is in the URL fragment and posted with the form).
	r.Get("/invite", s.invitePage)
	r.Post("/invite", s.inviteSubmit)

	// Everything else requires a fully authenticated admin and a CSRF token on writes.
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdmin, s.checkCSRF)
		r.Post("/logout", s.logout)
		r.Post("/session/keepalive", s.sessionKeepalive)
		r.Get("/account", s.accountPage)
		r.Post("/account/password", s.changePassword)
		r.Post("/account/2fa/start", s.start2FA)
		r.Post("/account/2fa/confirm", s.confirm2FA)
		r.Post("/account/2fa/disable", s.disable2FA)
		r.Post("/account/theme", s.setTheme)
		r.Post("/account/prefs", s.savePrefs)

		// Everything below: 2FA enrolled when required, then one permission per group. Object
		// handlers additionally check the object's tenant against the session (404 outside it).
		r.Group(func(r chi.Router) {
			r.Use(s.require2FAIfConfigured)
			r.With(s.require(permViewContent)).Group(func(r chi.Router) {
				r.Get("/", s.overview)
				r.Get("/videos", s.videosPage)
				r.Get("/videos/rows", s.finderRows)
				r.Get("/videos/{id}", s.videoPage)
				r.Get("/videos/{id}/quicklook", s.quickLook)
				r.Post("/videos/{id}/hls-link", s.previewLink)
			})
			r.With(s.require(permUpload)).Group(func(r chi.Router) {
				r.Get("/upload", s.uploadPage)
				r.Post("/upload/create", s.uploadCreate)
				r.Post("/upload/folders", s.ensureFolders)
				r.Post("/upload/cancel", s.uploadCancel)
				r.Post("/upload/token", s.uploadToken)
				r.Get("/upload/langs", s.uploadLangs)
			})
			r.With(s.require(permEditContent)).Group(func(r chi.Router) {
				r.Post("/videos/{id}/retry", s.retryVideo)
				r.Post("/videos/{id}/delete", s.deleteVideo)
				r.Post("/folders", s.createFolder)
				r.Post("/items/move", s.moveItems)
				r.Post("/items/delete", s.deleteItems)
				r.Post("/videos/{id}/rename", s.renameVideo)
				r.Post("/folders/{id}/rename", s.renameFolder)
				r.Post("/folders/{id}/move", s.moveFolder)
				r.Get("/folders/{id}/delete", s.deleteFolderPage)
				r.Post("/folders/{id}/delete", s.deleteFolder)
			})
			r.With(s.require(permTestLinks)).Post("/videos/{id}/test-link", s.createTestLink)
			// Audio languages and subtitles: the same permission as other video changes.
			r.With(s.require(permEditContent)).Group(func(r chi.Router) {
				r.Post("/videos/{id}/subtitles", s.addSubtitle)
				r.Post("/videos/{id}/subtitles/{sid}/update", s.updateSubtitle)
				r.Post("/videos/{id}/subtitles/{sid}/replace", s.replaceSubtitle)
				r.Post("/videos/{id}/subtitles/{sid}/delete", s.deleteSubtitle)
				r.Post("/videos/{id}/audio", s.createAudio)
				r.Post("/videos/{id}/audio/{aid}/update", s.updateAudio)
				r.Post("/videos/{id}/audio/{aid}/delete", s.deleteAudio)
			})
			r.With(s.require(permManageKeys)).Group(func(r chi.Router) {
				r.Get("/apikeys", s.apiKeysPage)
				r.Post("/apikeys", s.createAPIKey)
				r.Post("/apikeys/{id}/revoke", s.revokeAPIKey)
				r.Post("/apikeys/compat", s.createCompatToken)
				r.Post("/apikeys/compat/{id}/revoke", s.revokeCompatToken)
			})
			r.With(s.require(permManageWebhooks)).Group(func(r chi.Router) {
				r.Get("/webhooks", s.webhooksPage)
				r.Get("/webhooks/{id}", s.webhookPage)
				r.Post("/webhooks/deliveries/{id}/resend", s.resendDelivery)
			})
			r.With(s.require(permManageUsers)).Group(func(r chi.Router) {
				r.Get("/users", s.usersPage)
				r.Post("/users", s.createUser)
				r.Get("/users/{id}", s.userPage)
				r.Post("/users/{id}/role", s.changeRole)
				r.Post("/users/{id}/disable", s.disableUser)
				r.Post("/users/{id}/enable", s.enableUser)
				r.Post("/users/{id}/reset-2fa", s.resetUser2FA)
				r.Post("/users/{id}/invite", s.reinviteUser)
			})
			r.With(s.require(permViewAudit)).Get("/audit", s.auditPage)
			r.With(s.require(permManageTenants)).Group(func(r chi.Router) {
				r.Get("/tenants", s.tenantsPage)
				r.Post("/tenants", s.createTenant)
				r.Get("/tenants/{id}", s.tenantPage)
				r.Post("/tenants/{id}", s.updateTenant)
				r.Post("/tenants/{id}/compat", s.setTenantCompat)
				r.Post("/tenants/{id}/hls-lock", s.setTenantHLSLock)
				r.Post("/tenants/{id}/logo", s.setLogo)
				r.Post("/tenants/{id}/logo/clear", s.clearLogo)
				r.Get("/tenants/{id}/logo.png", s.tenantLogo)
			})
		})
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { s.errorPage(w, r, http.StatusNotFound, "err.not_found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.errorPage(w, r, http.StatusMethodNotAllowed, "err.method")
	})
	return r
}

// contentSecurityPolicy: no inline script or style, nothing from other origins. media/worker
// blob: are needed by hls.js in the player preview (media data: for the empty subtitle <track>
// elements it creates; also the browser-side duration check of audio files); frames are
// forbidden entirely.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; media-src 'self' blob: data:; worker-src 'self' blob:; font-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if !strings.HasPrefix(r.URL.Path, "/admin/static/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody caps admin request bodies (the largest is a 2 MiB logo).
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		next.ServeHTTP(w, r)
	})
}

// staticTypes are the static file types Go's built-in table lacks: without them the type would
// depend on the host's mime.types or on content sniffing.
var staticTypes = map[string]string{".woff2": "font/woff2"}

func staticHandler(fsys fs.FS) http.Handler {
	fsrv := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") || strings.Contains(r.URL.Path, "..") {
			http.NotFound(w, r)
			return
		}
		if ct, ok := staticTypes[path.Ext(r.URL.Path)]; ok {
			w.Header().Set("Content-Type", ct)
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fsrv.ServeHTTP(w, r)
	})
}

// ---- rendering ----------------------------------------------------------------------------

type pageData struct {
	Lang      string
	Title     string
	Nav       string
	Admin     *db.Admin
	CSRF      string
	Msg       string // i18n key of a flash message (whitelisted)
	MsgErr    bool
	Version   string
	Chunk     int64 // tus chunk size in bytes for the upload scripts
	GrafanaOK bool
	Data      any

	Brand            brandView
	Theme            string // system | light | dark (per user)
	SidebarCollapsed bool
	NavItems         []navItem
	Can              map[string]bool // permissions of the current user (hiding only)
	Prefs            UIPrefs         // validated per-user UI preferences (never the raw JSON)
}

// NavGroups are the visible sidebar entries in their titled groups.
func (pd pageData) NavGroups() []navGroup { return groupNav(pd.NavItems) }

func (s *Server) base(r *http.Request, nav, titleKey string) pageData {
	// Signed out, the pages are always dark (the sign-in design); signed in, the user's theme.
	pd := pageData{Lang: langFrom(r.Context()), Nav: nav, Title: titleKey, Version: adminassets.Version, Theme: "dark",
		Chunk: int64(s.Config.UploadChunkMB) << 20, Prefs: defaultPrefs(), Brand: s.brand.view()}
	if sess, ok := sessionFrom(r.Context()); ok {
		pd.CSRF = sess.CSRFToken
		if !sess.MFAPending { // a password-only session must not see navigation or account data
			pd.Admin = &sess.Admin
			pd.Theme = themeOf(pd.Admin)
			pd.Prefs = prefsOf(pd.Admin)
			for _, n := range navItems {
				if can(pd.Admin, n.Perm) {
					pd.NavItems = append(pd.NavItems, n)
				}
			}
			pd.Can = permNames(pd.Admin)
		}
	}
	if pd.Admin != nil {
		pd.SidebarCollapsed = pd.Prefs.SidebarCollapsed
		if c, err := r.Cookie(legacySidebarCookie); err == nil && c.Value == "1" {
			pd.SidebarCollapsed = true // set by the previous release; the script removes it once the preference is saved
		}
	}
	if m := r.URL.Query().Get("msg"); flashKeys[m] {
		pd.Msg = m
		pd.MsgErr = strings.HasPrefix(m, "err.")
	}
	return pd
}

// flashKeys are the only values accepted in ?msg= (no reflected content).
var flashKeys = map[string]bool{
	"ok.saved": true, "ok.created": true, "ok.revoked": true, "ok.deleted": true, "ok.retried": true,
	"ok.resent": true, "ok.logo_set": true, "ok.logo_cleared": true, "ok.password": true,
	"ok.2fa_on": true, "ok.2fa_off": true, "ok.logged_out": true,
	"ok.invite_accepted": true, "err.email_taken": true, "err.last_admin": true, "err.self": true,
	"err.folder_name": true, "err.folder_exists": true, "err.folder_depth": true, "err.folder_cycle": true,
	"err.invalid": true, "err.source_missing": true, "err.state": true, "err.session_expired": true,
	"err.2fa_required": true, "err.logo": true, "err.password": true, "err.totp": true, "err.rate": true,
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, pd pageData) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}
	name := "layout"
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "results" {
		name = "results" // htmx partial update of a filtered list
	}
	// Clone so the language-bound funcs never race between concurrent requests.
	tc, err := t.Clone()
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := tc.Funcs(funcsFor(pd.Lang)).ExecuteTemplate(&buf, name, pd); err != nil {
		logx.From(r.Context()).Error("admin render", "page", page, "err", err)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Method != http.MethodGet && r.Method != http.MethodHead {
		// A page rendered for a boosted POST: keep the address (a reload must not repeat the POST
		// or GET a POST-only route).
		w.Header().Set("HX-Push-Url", "false")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, key string) {
	pd := s.base(r, "", "err.title")
	pd.Data = key
	s.render(w, r, status, "error", pd)
}

// redirect sends the browser (or htmx) to target, optionally with a flash message key.
func redirect(w http.ResponseWriter, r *http.Request, target, msg string) {
	if msg != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "msg=" + url.QueryEscape(msg)
	}
	if r.Header.Get("HX-Request") == "true" {
		// HX-Location swaps the page in place (uploads in this tab keep running); the sign-in
		// pages are a different layout and need a full load.
		if strings.HasPrefix(target, "/admin/login") {
			w.Header().Set("HX-Redirect", target)
		} else {
			loc, _ := json.Marshal(map[string]string{"path": target, "target": "body"})
			w.Header().Set("HX-Location", string(loc))
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther) // #nosec G710 -- targets are local paths built by handlers or safeNext
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- audit ----------------------------------------------------------------------------------

// ClientIP is provided by the API's request middleware.
var ClientIP = func(ctx context.Context) string { return "" }

// audit records an action; its tenant is the actor's tenant (nil for platform admins and
// anonymous events). auditT names the tenant explicitly (an action on another tenant's object).
func (s *Server) audit(r *http.Request, a *db.Admin, email, action, targetType, targetID string, details map[string]any, success bool) {
	var tenantID *string
	if a != nil {
		tenantID = a.TenantID
	}
	s.auditT(r, tenantID, a, email, action, targetType, targetID, details, success)
}

func (s *Server) auditT(r *http.Request, tenantID *string, a *db.Admin, email, action, targetType, targetID string, details map[string]any, success bool) {
	var id *string
	if a != nil {
		id = &a.ID
		email = a.Email
	}
	if details == nil {
		details = map[string]any{}
	}
	b, _ := json.Marshal(details)
	err := s.q.InsertAudit(context.WithoutCancel(r.Context()), db.InsertAuditParams{
		AdminID: id, AdminEmail: email, TenantID: tenantID, Action: action, TargetType: targetType, TargetID: targetID,
		Details: b, Success: success, Ip: ClientIP(r.Context()),
	})
	if err != nil {
		logx.From(r.Context()).Error("audit log write failed", "action", action, "err", err)
	}
	logx.From(r.Context()).Info("admin action", "action", action, "admin", email, "target", targetType+":"+targetID, "success", success)
}

func (s *Server) actor(r *http.Request) *db.Admin {
	if sess, ok := sessionFrom(r.Context()); ok {
		return &sess.Admin
	}
	return nil
}
