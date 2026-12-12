package admin

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/logx"
)

// Cookie names. The __Host- prefix makes browsers enforce Secure, Path=/ and no Domain, so
// the cookie can't be set or shadowed by another subdomain.
const (
	sessionCookie = "__Host-ms_admin"
	preCookie     = "__Host-ms_admin_pre" // anonymous: binds the login form's CSRF token
	langCookie    = "ms_admin_lang"
	mfaWindow     = 5 * time.Minute // lifetime of a password-ok, TOTP-pending session
	touchEvery    = time.Minute
)

// Session is the authenticated state attached to a request.
type Session struct {
	ID         string
	Admin      db.Admin
	CSRFToken  string
	MFAPending bool
}

type sessionKey struct{}

func sessionFrom(ctx context.Context) (*Session, bool) {
	s, ok := ctx.Value(sessionKey{}).(*Session)
	return s, ok
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing is unrecoverable
	}
	return hex.EncodeToString(b)
}

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func clearCookie(w http.ResponseWriter, name string) { setCookie(w, name, "", -1) }

// newSession stores a session and sets the cookie. Only the token's hash is stored.
func (s *Server) newSession(w http.ResponseWriter, r *http.Request, a db.Admin, mfaPending bool) error {
	tok := randomHex(32)
	lifetime := s.Config.SessionMax
	if mfaPending {
		lifetime = mfaWindow
	}
	_, err := s.q.CreateAdminSession(r.Context(), db.CreateAdminSessionParams{
		ID: hashToken(tok), AdminID: a.ID, CsrfToken: randomHex(32), MfaPending: mfaPending,
		Ip: ClientIP(r.Context()), UserAgent: truncate(r.UserAgent(), 300), ExpiresAt: s.Now().Add(lifetime),
	})
	if err != nil {
		return err
	}
	setCookie(w, sessionCookie, tok, 0) // session cookie: gone when the browser closes
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// loadSession resolves the session cookie. Expired sessions (idle or absolute) are deleted.
func (s *Server) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || len(c.Value) != 64 {
			next.ServeHTTP(w, r)
			return
		}
		id := hashToken(c.Value)
		row, err := s.q.GetAdminSession(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			clearCookie(w, sessionCookie)
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			logx.From(r.Context()).Error("admin session lookup", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		now := s.Now()
		if now.After(row.ExpiresAt) || now.Sub(row.LastSeenAt) > s.Config.SessionIdle {
			_ = s.q.DeleteAdminSession(r.Context(), id)
			clearCookie(w, sessionCookie)
			r = r.WithContext(context.WithValue(r.Context(), expiredKey{}, true))
			next.ServeHTTP(w, r)
			return
		}
		a, err := s.q.GetAdmin(r.Context(), row.AdminID)
		if err != nil || a.DisabledAt != nil || a.PasswordHash == nil || !validAccount(&a) {
			_ = s.q.DeleteAdminSession(r.Context(), id)
			clearCookie(w, sessionCookie)
			next.ServeHTTP(w, r)
			return
		}
		// The upload keepalive decides itself whether to extend the session (only while upload
		// bytes are moving); polling it must not count as activity.
		if now.Sub(row.LastSeenAt) > touchEvery && !isKeepalive(r) {
			_ = s.q.TouchAdminSession(r.Context(), db.TouchAdminSessionParams{ID: id, At: now})
		}
		sess := &Session{ID: id, Admin: a, CSRFToken: row.CsrfToken, MFAPending: row.MfaPending}
		ctx := context.WithValue(r.Context(), sessionKey{}, sess)
		ctx = logx.With(ctx, logx.From(ctx).With("admin", a.Email))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type expiredKey struct{}

// keepalivePath is the session keepalive of the upload manager (see sessionKeepalive).
const keepalivePath = "/admin/session/keepalive"

func isKeepalive(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == keepalivePath
}

// requireAdmin lets only fully authenticated (password + TOTP if enabled) admins through.
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessionFrom(r.Context())
		if ok && !sess.MFAPending {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.errorPage(w, r, http.StatusForbidden, "err.unauthenticated")
			return
		}
		target := "/admin/login"
		if r.Context().Value(expiredKey{}) != nil {
			target += "?msg=err.session_expired"
		} else if p := r.URL.RequestURI(); p != "/admin/" && p != "/admin" {
			target += "?next=" + url.QueryEscape(p)
		}
		redirect(w, r, target, "")
	})
}

// require2FAIfConfigured sends users without TOTP to the account page when 2FA is mandatory
// (globally via ADMIN_REQUIRE_2FA, or for the account: every invited user).
func (s *Server) require2FAIfConfigured(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sess, ok := sessionFrom(r.Context()); ok && (s.Config.Require2FA || sess.Admin.Require2fa) && !sess.Admin.TotpEnabled {
			redirect(w, r, "/admin/account", "err.2fa_required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects cross-site requests using Fetch Metadata / Origin (defence in depth next
// to the CSRF token and SameSite=Strict cookies).
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// checkCSRF requires the session's CSRF token on every state-changing request, either as the
// X-CSRF-Token header (htmx, fetch) or the _csrf form field.
func (s *Server) checkCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		sess, ok := sessionFrom(r.Context())
		tok := r.Header.Get("X-CSRF-Token")
		if tok == "" {
			tok = r.PostFormValue("_csrf")
		}
		if !ok || !sameOrigin(r) || tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRFToken)) != 1 {
			logx.From(r.Context()).Warn("admin csrf check failed", "path", r.URL.Path)
			s.errorPage(w, r, http.StatusForbidden, "err.csrf")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loginCSRF derives the login form token from the anonymous pre-session cookie.
func (s *Server) loginCSRF(pre string) string {
	m := hmac.New(sha256.New, s.csrfKey)
	m.Write([]byte(pre))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) preToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(preCookie); err == nil && len(c.Value) == 64 {
		return c.Value
	}
	v := randomHex(32)
	setCookie(w, preCookie, v, 3600)
	return v
}

func (s *Server) validLoginCSRF(r *http.Request) bool {
	c, err := r.Cookie(preCookie)
	if err != nil || len(c.Value) != 64 || !sameOrigin(r) {
		return false
	}
	return hmac.Equal([]byte(r.PostFormValue("_csrf")), []byte(s.loginCSRF(c.Value)))
}
