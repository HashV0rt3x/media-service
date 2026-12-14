package admin

import (
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/logx"
)

type loginView struct {
	CSRF  string
	Next  string
	Error string // i18n key
	Email string
}

func safeNext(n string) string {
	// Only same-site admin paths; no scheme, no //host, no backslashes.
	if strings.HasPrefix(n, "/admin") && !strings.HasPrefix(n, "//") && !strings.ContainsAny(n, "\\\r\n") &&
		!strings.HasPrefix(n, "/admin/login") {
		return n
	}
	return "/admin/"
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if sess, ok := sessionFrom(r.Context()); ok && !sess.MFAPending {
		redirect(w, r, "/admin/", "")
		return
	}
	pd := s.base(r, "", "login.title")
	pd.Data = loginView{CSRF: s.loginCSRF(s.preToken(w, r)), Next: safeNext(r.URL.Query().Get("next"))}
	s.render(w, r, http.StatusOK, "login", pd)
}

func (s *Server) loginFailed(w http.ResponseWriter, r *http.Request, status int, email, errKey string) {
	pd := s.base(r, "", "login.title")
	pd.Data = loginView{CSRF: s.loginCSRF(s.preToken(w, r)), Next: safeNext(r.PostFormValue("next")), Error: errKey, Email: email}
	s.render(w, r, status, "login", pd)
}

// maxEmailLen is the longest e-mail address sign-in reads (RFC 5321 path limit).
const maxEmailLen = 254

// overLimit takes one attempt from the client IP's budget for guessing secrets (sign-in, the 2FA
// code, invites, turning 2FA off: one budget), and sets Retry-After when there is none left.
func (s *Server) overLimit(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := s.loginLimit.Allow("ip:" + ClientIP(r.Context()))
	if !ok {
		w.Header().Set("Retry-After", itoa(int(wait.Seconds())+1))
	}
	return !ok
}

// throttled applies the per-IP login limiter.
func (s *Server) throttled(w http.ResponseWriter, r *http.Request) bool {
	if s.overLimit(w, r) {
		email := strings.ToLower(strings.TrimSpace(r.PostFormValue("email")))
		if len(email) > maxEmailLen { // anyone can send it: the audit log keeps only what sign-in would read
			email = ""
		}
		s.audit(r, nil, email, "login.rate_limited", "", "", nil, false)
		s.loginFailed(w, r, http.StatusTooManyRequests, "", "login.err_rate")
		return true
	}
	return false
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.validLoginCSRF(r) {
		s.loginFailed(w, r, http.StatusForbidden, "", "err.csrf")
		return
	}
	if s.throttled(w, r) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.PostFormValue("email")))
	pw := r.PostFormValue("password")
	if len(email) > maxEmailLen || len(pw) > MaxPasswordLen*4 {
		s.loginFailed(w, r, http.StatusUnauthorized, "", "login.err_invalid")
		return
	}
	a, err := s.q.GetAdminByEmail(r.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = VerifyPassword(pw, dummyHash) // same work as a real account
		s.audit(r, nil, email, "login.failure", "admin", "", map[string]any{"reason": "unknown_account"}, false)
		s.loginFailed(w, r, http.StatusUnauthorized, email, "login.err_invalid")
		return
	}
	if err != nil {
		logx.From(r.Context()).Error("admin login lookup", "err", err)
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	ok, verr := VerifyPassword(pw, hashOf(a))
	now := s.Now()
	switch {
	case a.PasswordHash == nil: // invite not accepted yet: same answer and work as a wrong password
		s.audit(r, &a, "", "login.failure", "admin", a.ID, map[string]any{"reason": "invite_pending"}, false)
		s.loginFailed(w, r, http.StatusUnauthorized, email, "login.err_invalid")
		return
	case a.DisabledAt != nil:
		s.audit(r, &a, "", "login.failure", "admin", a.ID, map[string]any{"reason": "disabled"}, false)
		s.loginFailed(w, r, http.StatusUnauthorized, email, "login.err_invalid")
		return
	case a.LockedUntil != nil && now.Before(*a.LockedUntil):
		// Same message as a wrong password: don't reveal which accounts exist or are locked.
		s.audit(r, &a, "", "login.locked", "admin", a.ID, nil, false)
		s.loginFailed(w, r, http.StatusUnauthorized, email, "login.err_invalid")
		return
	case verr != nil || !ok:
		s.recordFailure(r, a, "password")
		s.loginFailed(w, r, http.StatusUnauthorized, email, "login.err_invalid")
		return
	}
	if a.TotpEnabled {
		if err := s.newSession(w, r, a, true); err != nil {
			s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
			return
		}
		clearCookie(w, preCookie)
		redirect(w, r, "/admin/login/totp?next="+urlEscape(safeNext(r.PostFormValue("next"))), "")
		return
	}
	s.finishLogin(w, r, a, "")
}

func (s *Server) recordFailure(r *http.Request, a db.Admin, kind string) {
	upd, err := s.q.RecordAdminLoginFailure(r.Context(), db.RecordAdminLoginFailureParams{
		ID: a.ID, MaxFailures: int32(s.Config.LockoutFailures), LockSeconds: s.Config.LockoutDuration.Seconds(), // #nosec G115
	})
	if err != nil {
		logx.From(r.Context()).Error("record login failure", "err", err)
		return
	}
	s.audit(r, &a, "", "login.failure", "admin", a.ID, map[string]any{"reason": kind, "failures": upd.FailedLogins}, false)
	if upd.LockedUntil != nil && upd.FailedLogins == int32(s.Config.LockoutFailures) { // #nosec G115
		s.audit(r, &a, "", "account.locked", "admin", a.ID, map[string]any{"until": upd.LockedUntil.UTC().Format(time.RFC3339)}, false)
		_ = s.q.DeleteAdminSessionsForAdmin(r.Context(), a.ID)
	}
}

// finishLogin rotates to a fresh, fully authenticated session (no session fixation).
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, a db.Admin, oldSession string) {
	if oldSession != "" {
		_ = s.q.DeleteAdminSession(r.Context(), oldSession)
	}
	if err := s.q.RecordAdminLoginSuccess(r.Context(), a.ID); err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	if err := s.newSession(w, r, a, false); err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	clearCookie(w, preCookie)
	s.audit(r, &a, "", "login.success", "admin", a.ID, map[string]any{"2fa": a.TotpEnabled}, true)
	next := safeNext(r.PostFormValue("next"))
	if next == "/admin/" {
		next = safeNext(r.URL.Query().Get("next"))
	}
	redirect(w, r, next, "")
}

func (s *Server) totpPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := sessionFrom(r.Context())
	if !ok || !sess.MFAPending {
		redirect(w, r, "/admin/login", "")
		return
	}
	pd := s.base(r, "", "totp.title")
	pd.Data = loginView{Next: safeNext(r.URL.Query().Get("next"))}
	s.render(w, r, http.StatusOK, "totp", pd)
}

func (s *Server) totpSubmit(w http.ResponseWriter, r *http.Request) {
	sess, ok := sessionFrom(r.Context())
	if !ok || !sess.MFAPending {
		redirect(w, r, "/admin/login", "")
		return
	}
	if !sameOrigin(r) || !constEq(r.PostFormValue("_csrf"), sess.CSRFToken) {
		s.errorPage(w, r, http.StatusForbidden, "err.csrf")
		return
	}
	if s.throttled(w, r) {
		return
	}
	a := sess.Admin
	fail := func() {
		s.recordFailure(r, a, "totp")
		pd := s.base(r, "", "totp.title")
		pd.Data = loginView{Next: safeNext(r.PostFormValue("next")), Error: "totp.err_invalid"}
		s.render(w, r, http.StatusUnauthorized, "totp", pd)
	}
	if a.LockedUntil != nil && s.Now().Before(*a.LockedUntil) {
		_ = s.q.DeleteAdminSession(r.Context(), sess.ID)
		clearCookie(w, sessionCookie)
		s.audit(r, &a, "", "login.locked", "admin", a.ID, nil, false)
		redirect(w, r, "/admin/login", "")
		return
	}
	secret, err := s.Sealer.Open(a.TotpSecretEnc, "admin-totp:"+a.ID)
	if err != nil {
		fail()
		return
	}
	step, ok := VerifyTOTP(secret, r.PostFormValue("code"), s.Now())
	if !ok {
		fail()
		return
	}
	// Each code works once: reject a step at or before the last accepted one.
	if n, err := s.q.UseAdminTOTPStep(r.Context(), db.UseAdminTOTPStepParams{ID: a.ID, Step: step}); err != nil || n == 0 {
		s.audit(r, &a, "", "login.totp_replay", "admin", a.ID, nil, false)
		fail()
		return
	}
	s.finishLogin(w, r, a, sess.ID)
}

// totpCancel is "Back" on the code step: it ends the password-only session, so the next sign-in
// starts from the beginning (/logout needs a full session). Anyone else just goes to the sign-in page.
func (s *Server) totpCancel(w http.ResponseWriter, r *http.Request) {
	if sess, ok := sessionFrom(r.Context()); ok && sess.MFAPending {
		if !sameOrigin(r) || !constEq(r.PostFormValue("_csrf"), sess.CSRFToken) {
			s.errorPage(w, r, http.StatusForbidden, "err.csrf")
			return
		}
		_ = s.q.DeleteAdminSession(r.Context(), sess.ID)
		clearCookie(w, sessionCookie)
	}
	target := "/admin/login"
	if next := safeNext(r.PostFormValue("next")); next != "/admin/" {
		target += "?next=" + urlEscape(next)
	}
	redirect(w, r, target, "")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	_ = s.q.DeleteAdminSession(r.Context(), sess.ID)
	clearCookie(w, sessionCookie)
	// Signing out ends every upload of the user (all tabs and devices): tokens issued so far
	// stop working and bodies in flight are cut off.
	if err := s.revokeUploadTokens(r.Context(), s.q, sess.Admin.ID); err != nil {
		logx.From(r.Context()).Error("revoke upload tokens", "err", err)
	}
	s.stopUploads(r.Context(), sess.Admin.ID)
	s.audit(r, &sess.Admin, "", "logout", "admin", sess.Admin.ID, nil, true)
	redirect(w, r, "/admin/login", "ok.logged_out")
}

// ---- account: password and 2FA ---------------------------------------------------------------

type accountView struct {
	TOTPEnabled bool
	Required    bool // 2FA mandatory (ADMIN_REQUIRE_2FA or invited user)
	Role        string
	TenantName  string
	PendingURI  template.URL // otpauth:// link, built by us (html/template would neutralise the scheme)
	PendingKey  string
	IdleMinutes int // the session ends after this long without a request
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	pd := s.base(r, "account", "account.title")
	pd.Data = s.accountData(r, accountView{TOTPEnabled: sess.Admin.TotpEnabled})
	s.render(w, r, http.StatusOK, "account", pd)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	a := sess.Admin
	ok, err := VerifyPassword(r.PostFormValue("current"), hashOf(a))
	newPw := r.PostFormValue("new")
	if err != nil || !ok || CheckPolicy(newPw) != nil || newPw != r.PostFormValue("confirm") {
		s.audit(r, &a, "", "password.change", "admin", a.ID, nil, false)
		redirect(w, r, "/admin/account", "err.password")
		return
	}
	h, err := HashPassword(newPw)
	if err == nil {
		err = s.q.SetAdminPassword(r.Context(), db.SetAdminPasswordParams{ID: a.ID, PasswordHash: &h})
	}
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	// Other sessions of this admin end; this one is rotated.
	_ = s.q.DeleteAdminSessionsForAdmin(r.Context(), a.ID)
	if err := s.newSession(w, r, a, false); err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	s.audit(r, &a, "", "password.change", "admin", a.ID, nil, true)
	redirect(w, r, "/admin/account", "ok.password")
}

// start2FA generates a secret, stores it sealed but disabled, and shows it for enrolment.
func (s *Server) start2FA(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	a := sess.Admin
	if a.TotpEnabled {
		redirect(w, r, "/admin/account", "")
		return
	}
	secret, err := NewTOTPSecret()
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	sealed, err := s.Sealer.Seal(secret, "admin-totp:"+a.ID)
	if err == nil {
		err = s.q.SetAdminTOTP(r.Context(), db.SetAdminTOTPParams{ID: a.ID, TotpSecretEnc: sealed, TotpEnabled: false})
	}
	if err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	pd := s.base(r, "account", "account.title")
	pd.Data = s.accountData(r, accountView{PendingKey: groupKey(secret), PendingURI: template.URL(ProvisioningURI(s.Config.Issuer, a.Email, secret))}) // #nosec G203 -- fixed scheme, escaped values
	s.render(w, r, http.StatusOK, "account", pd)
}

func groupKey(k string) string {
	var b strings.Builder
	for i, c := range k {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (s *Server) confirm2FA(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	a := sess.Admin
	if a.TotpEnabled || a.TotpSecretEnc == nil {
		redirect(w, r, "/admin/account", "")
		return
	}
	secret, err := s.Sealer.Open(a.TotpSecretEnc, "admin-totp:"+a.ID)
	step, ok := VerifyTOTP(secret, r.PostFormValue("code"), s.Now())
	if err != nil || !ok {
		s.audit(r, &a, "", "2fa.enable", "admin", a.ID, nil, false)
		redirect(w, r, "/admin/account", "err.totp")
		return
	}
	if err := s.q.SetAdminTOTP(r.Context(), db.SetAdminTOTPParams{ID: a.ID, TotpSecretEnc: a.TotpSecretEnc, TotpEnabled: true}); err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	_, _ = s.q.UseAdminTOTPStep(r.Context(), db.UseAdminTOTPStepParams{ID: a.ID, Step: step})
	s.audit(r, &a, "", "2fa.enable", "admin", a.ID, nil, true)
	redirect(w, r, "/admin/account", "ok.2fa_on")
}

// disable2FA needs the password and a current code, guarded as at sign-in: the IP's attempt budget,
// wrong answers count towards the account lockout (which ends every session), and a code works once.
func (s *Server) disable2FA(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	a := sess.Admin
	if s.Config.Require2FA || a.Require2fa {
		s.audit(r, &a, "", "2fa.disable", "admin", a.ID, map[string]any{"reason": "required"}, false)
		redirect(w, r, "/admin/account", "err.2fa_required")
		return
	}
	if s.overLimit(w, r) {
		s.audit(r, &a, "", "2fa.disable", "admin", a.ID, map[string]any{"reason": "rate_limited"}, false)
		redirect(w, r, "/admin/account", "err.rate")
		return
	}
	if !a.TotpEnabled {
		s.audit(r, &a, "", "2fa.disable", "admin", a.ID, map[string]any{"reason": "not_enabled"}, false)
		redirect(w, r, "/admin/account", "err.totp")
		return
	}
	pwOK, _ := VerifyPassword(r.PostFormValue("password"), hashOf(a))
	secret, err := s.Sealer.Open(a.TotpSecretEnc, "admin-totp:"+a.ID)
	step, codeOK := VerifyTOTP(secret, r.PostFormValue("code"), s.Now())
	if err != nil || !pwOK || !codeOK {
		s.audit(r, &a, "", "2fa.disable", "admin", a.ID, nil, false)
		s.recordFailure(r, a, "2fa_disable")
		redirect(w, r, "/admin/account", "err.totp")
		return
	}
	if n, err := s.q.UseAdminTOTPStep(r.Context(), db.UseAdminTOTPStepParams{ID: a.ID, Step: step}); err != nil || n == 0 {
		s.audit(r, &a, "", "2fa.disable", "admin", a.ID, map[string]any{"reason": "replay"}, false)
		s.recordFailure(r, a, "2fa_disable_replay")
		redirect(w, r, "/admin/account", "err.totp")
		return
	}
	if err := s.q.SetAdminTOTP(r.Context(), db.SetAdminTOTPParams{ID: a.ID, TotpEnabled: false}); err != nil {
		s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
		return
	}
	s.audit(r, &a, "", "2fa.disable", "admin", a.ID, nil, true)
	redirect(w, r, "/admin/account", "ok.2fa_off")
}

// accountData adds the role, tenant and 2FA requirement of the signed-in user.
func (s *Server) accountData(r *http.Request, v accountView) accountView {
	sess, _ := sessionFrom(r.Context())
	v.Role = sess.Admin.Role
	v.Required = s.Config.Require2FA || sess.Admin.Require2fa
	v.IdleMinutes = max(1, int(s.Config.SessionIdle/time.Minute))
	if sess.Admin.TenantID != nil {
		if t, err := s.q.GetTenant(r.Context(), *sess.Admin.TenantID); err == nil {
			v.TenantName = t.Name
		}
	}
	return v
}
