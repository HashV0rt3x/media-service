package admin_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/admin"
	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/httpapi"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/uploadactivity"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

const testPassword = "correct horse battery staple"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	t      *testing.T
	srv    *httptest.Server
	pool   *pgxpool.Pool
	q      *db.Queries
	clock  *clock
	sealer *webhook.Sealer
	videos *video.Service
	store  *storage.LocalFS
	routes chi.Routes
	jobs   *jobRecorder
	// uploads is the upload activity registry shared by the admin panel and the tus handler
	// (newAPIEnv only).
	uploads *uploadactivity.Registry
}

type jobRecorder struct {
	mu   sync.Mutex
	jobs []string
}

func (j *jobRecorder) EnqueueTranscode(_ context.Context, _ pgx.Tx, id string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.jobs = append(j.jobs, "transcode:"+id)
	return nil
}
func (j *jobRecorder) EnqueuePurge(context.Context, pgx.Tx, string) error          { return nil }
func (j *jobRecorder) EnqueueSprites(context.Context, pgx.Tx, string, int32) error { return nil }
func (j *jobRecorder) EnqueueWebhook(_ context.Context, _ pgx.Tx, id string, _ int) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.jobs = append(j.jobs, "webhook:"+id)
	return nil
}

var _ queue.Queue = (*jobRecorder)(nil)

func newEnv(t *testing.T, mutate func(*admin.Config)) *env {
	t.Helper()
	return buildEnv(t, mutate, false)
}

// newAPIEnv also serves the public API (/v1/uploads) next to /admin, wired as in cmd/api: the
// tus handler checks admin-issued upload tokens with the admin server and shares the upload
// activity registry with it.
func newAPIEnv(t *testing.T, mutate func(*admin.Config)) *env {
	t.Helper()
	return buildEnv(t, mutate, true)
}

func buildEnv(t *testing.T, mutate func(*admin.Config), withAPI bool) *env {
	t.Helper()
	pool := dbtest.New(t)
	store, _ := storage.NewLocalFS(t.TempDir())
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{9}, 32))
	jobs := &jobRecorder{}
	vs := video.NewService(pool, jobs, nil, 1<<40)
	ck := &clock{t: time.Now()}
	cfg := admin.Config{TokenSecret: strings.Repeat("k", 32), GrafanaURL: "http://grafana.local"}
	if mutate != nil {
		mutate(&cfg)
	}
	admin.ClientIP = func(ctx context.Context) string { return ctxIP(ctx) }
	reg := uploadactivity.New(ck.now)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	trk := tracks.New(pool, store, nil, nil)
	s, err := admin.New(admin.Deps{
		Config: cfg, Pool: pool, Videos: vs, Store: store, Sealer: sealer,
		Signer: auth.NewSigner(strings.Repeat("t", 32)), Links: auth.NewSecureLinker(strings.Repeat("s", 32)),
		Queue: jobs, Tracks: trk, WebhookMaxAttempts: 5, Log: log, Now: ck.now,
		Uploads: reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	top := h
	if withAPI {
		api, err := httpapi.NewRouter(httpapi.Deps{
			Config: &config.Config{PublicBaseURL: &url.URL{Scheme: "http", Host: "localhost"}, MaxUploadBytes: 1 << 30,
				UploadTokenTTL: time.Hour, PlaybackTTL: time.Hour, PlaybackMaxTTL: 2 * time.Hour, TokenSecret: strings.Repeat("t", 32)},
			Log: log, DB: pool, Videos: vs, APIKeys: auth.NewAPIKeyAuthenticator(db.New(pool)),
			Signer: auth.NewSigner(strings.Repeat("t", 32)), Links: auth.NewSecureLinker(strings.Repeat("s", 32)),
			Uploads: store, Pool: pool, Tracks: trk,
			Admin: h, AdminGrants: s, UploadActivity: reg,
		})
		if err != nil {
			t.Fatal(err)
		}
		top = api
	}
	root := chi.NewRouter()
	root.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := r.Header.Get("X-Test-IP")
			if ip == "" {
				ip, _, _ = net.SplitHostPort(r.RemoteAddr)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ipKey{}, ip)))
		})
	})
	if withAPI {
		root.Mount("/", top)
	} else {
		root.Mount("/admin", h)
	}
	e := &env{t: t, srv: httptest.NewServer(root), pool: pool, q: db.New(pool), clock: ck, sealer: sealer, videos: vs, store: store, routes: h.(chi.Routes), jobs: jobs, uploads: reg}
	t.Cleanup(e.srv.Close)
	return e
}

type ipKey struct{}

func ctxIP(ctx context.Context) string { s, _ := ctx.Value(ipKey{}).(string); return s }

// createAdmin creates an active platform admin.
func (e *env) createAdmin(email string) db.Admin {
	return e.createUser(email, admin.RolePlatformAdmin, nil)
}

var testHash string

// createUser creates an active user (password = testPassword, no 2FA requirement).
func (e *env) createUser(email, role string, tenantID *string) db.Admin {
	e.t.Helper()
	if testHash == "" {
		h, err := admin.HashPassword(testPassword)
		if err != nil {
			e.t.Fatal(err)
		}
		testHash = h
	}
	h := testHash
	a, err := e.q.CreateAdmin(context.Background(), db.CreateAdminParams{Email: email, Name: "Test", PasswordHash: &h, Role: role, TenantID: tenantID})
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

// browser keeps cookies manually: Go's cookie jar won't send Secure cookies over plain http.
type browser struct {
	e       *env
	cookies map[string]*http.Cookie
	ip      string
	last    *http.Response
}

func (e *env) browser() *browser {
	return &browser{e: e, cookies: map[string]*http.Cookie{}, ip: "198.51.100.1"}
}

func (b *browser) do(method, path string, form url.Values, hdr map[string]string) (*http.Response, string) {
	b.e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, b.e.srv.URL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Test-IP", b.ip)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	data, _ := io.ReadAll(resp.Body)
	b.last = resp
	return resp, string(data)
}

func (b *browser) get(path string) (*http.Response, string) {
	return b.do(http.MethodGet, path, nil, nil)
}

var csrfRe = regexp.MustCompile(`name="_csrf" value="([0-9a-f]{64})"`)

func formCSRF(page string) string {
	m := csrfRe.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return m[1]
}

func (b *browser) login(email, password string) *http.Response {
	_, page := b.get("/admin/login")
	resp, _ := b.do(http.MethodPost, "/admin/login", url.Values{"_csrf": {formCSRF(page)}, "email": {email}, "password": {password}}, nil)
	return resp
}

// post submits a form with the session's CSRF token taken from the given page.
func (b *browser) post(path string, form url.Values) (*http.Response, string) {
	_, page := b.get("/admin/account")
	if form == nil {
		form = url.Values{}
	}
	form.Set("_csrf", formCSRF(page))
	return b.do(http.MethodPost, path, form, nil)
}

func (e *env) auditActions() []string {
	rows, err := e.q.ListAudit(context.Background(), db.ListAuditParams{Lim: 1000})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for i := len(rows) - 1; i >= 0; i-- {
		out = append(out, rows[i].Action)
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// ---- tests -----------------------------------------------------------------------------------

func TestLoginLogoutAndHeaders(t *testing.T) {
	e := newEnv(t, nil)
	e.createAdmin("ops@example.uz")
	b := e.browser()

	resp, _ := b.get("/admin/")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/login" {
		t.Fatalf("anonymous overview: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, page := b.get("/admin/login")
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") ||
		!strings.Contains(csp, "frame-ancestors 'none'") || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("login page headers: %d csp=%q", resp.StatusCode, csp)
	}
	if strings.Contains(page, "<script>") || regexp.MustCompile(`(?i)\son[a-z]+=`).MatchString(page) || strings.Contains(page, "style=") {
		t.Fatal("inline script, event handler or style attribute in page")
	}

	// Missing / wrong login CSRF.
	resp, _ = b.do(http.MethodPost, "/admin/login", url.Values{"email": {"ops@example.uz"}, "password": {testPassword}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login without csrf: %d", resp.StatusCode)
	}
	// Wrong password and unknown account give the same answer.
	r1 := b.login("ops@example.uz", "wrong password!!")
	r2 := b.login("nobody@example.uz", "wrong password!!")
	if r1.StatusCode != 401 || r2.StatusCode != 401 {
		t.Fatalf("bad logins: %d %d", r1.StatusCode, r2.StatusCode)
	}
	resp = b.login("OPS@example.uz ", testPassword)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/" {
		t.Fatalf("login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	c := b.cookies["__Host-ms_admin"]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 0 {
		t.Fatalf("session cookie flags: %+v", c)
	}
	var stored int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM admin_sessions WHERE id = $1", c.Value).Scan(&stored)
	if stored != 0 {
		t.Fatal("raw session token stored in the database")
	}
	resp, page = b.get("/admin/")
	if resp.StatusCode != 200 || !strings.Contains(page, "ops@example.uz") || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("overview: %d", resp.StatusCode)
	}
	resp, _ = b.post("/admin/logout", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	// The old cookie value no longer works even if replayed.
	b.cookies["__Host-ms_admin"] = c
	if resp, _ := b.get("/admin/"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("session usable after logout: %d", resp.StatusCode)
	}
	acts := e.auditActions()
	for _, want := range []string{"login.failure", "login.success", "logout"} {
		if !contains(acts, want) {
			t.Errorf("audit missing %s: %v", want, acts)
		}
	}
	var ip string
	_ = e.pool.QueryRow(context.Background(), "SELECT ip FROM admin_audit_log WHERE action='login.success'").Scan(&ip)
	if ip != "198.51.100.1" {
		t.Fatalf("audit ip %q", ip)
	}
}

func TestLockout(t *testing.T) {
	e := newEnv(t, func(c *admin.Config) { c.LockoutFailures = 5; c.LockoutDuration = 15 * time.Minute })
	e.createAdmin("ops@example.uz")
	b := e.browser()
	for i := 0; i < 5; i++ {
		b.ip = "198.51.100." + itoa(10+i) // different IPs: lockout is per account, not per IP
		if r := b.login("ops@example.uz", "nope nope nope"); r.StatusCode != 401 {
			t.Fatalf("attempt %d: %d", i, r.StatusCode)
		}
	}
	// Correct password is refused while locked, with the same generic message.
	if r := b.login("ops@example.uz", testPassword); r.StatusCode != 401 {
		t.Fatalf("locked account accepted: %d", r.StatusCode)
	}
	acts := e.auditActions()
	if !contains(acts, "account.locked") || !contains(acts, "login.locked") {
		t.Fatalf("audit: %v", acts)
	}
	e.clock.add(16 * time.Minute)
	if r := b.login("ops@example.uz", testPassword); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("after lockout expiry: %d", r.StatusCode)
	}
	a, _ := e.q.GetAdminByEmail(context.Background(), "ops@example.uz")
	if a.FailedLogins != 0 || a.LockedUntil != nil {
		t.Fatalf("counter not reset: %+v", a)
	}
}

func TestLoginRateLimitPerIP(t *testing.T) {
	e := newEnv(t, func(c *admin.Config) { c.LockoutFailures = 1000 })
	e.createAdmin("ops@example.uz")
	b := e.browser()
	codes := map[int]int{}
	for i := 0; i < 13; i++ {
		codes[b.login("ops@example.uz", "nope nope nope").StatusCode]++
	}
	if codes[401] != 10 || codes[429] != 3 {
		t.Fatalf("codes %v", codes)
	}
	if b.last.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// The refusals are audited with the address sign-in would read, never more than that: a
	// megabyte "e-mail" from a throttled IP leaves no megabyte in the log (or the overview).
	huge := strings.Repeat("x", 1<<20) + "@example.uz"
	if r := b.login(huge, "nope nope nope"); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("huge e-mail: %d", r.StatusCode)
	}
	rows, err := e.pool.Query(context.Background(), `SELECT admin_email FROM admin_audit_log WHERE action = 'login.rate_limited' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	emails, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(emails) != 4 || emails[0] != "ops@example.uz" || emails[3] != "" {
		t.Fatalf("audited addresses: %d rows, first %.40q, last %d bytes", len(emails), emails[0], len(emails[len(emails)-1]))
	}
	// Even the correct password is throttled from this IP; another IP still works.
	if r := b.login("ops@example.uz", testPassword); r.StatusCode != 429 {
		t.Fatalf("throttled ip: %d", r.StatusCode)
	}
	b2 := e.browser()
	b2.ip = "203.0.113.9"
	if r := b2.login("ops@example.uz", testPassword); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("other ip: %d", r.StatusCode)
	}
}

var keyRe = regexp.MustCompile(`id="totp-key" class="secret">([A-Z2-7 ]+)<`)

func TestTwoFactor(t *testing.T) {
	e := newEnv(t, nil)
	e.createAdmin("ops@example.uz")
	b := e.browser()
	b.login("ops@example.uz", testPassword)

	_, page := b.post("/admin/account/2fa/start", nil)
	m := keyRe.FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "otpauth://totp/") {
		t.Fatalf("enrolment page lacks key/uri")
	}
	secret := strings.ReplaceAll(m[1], " ", "")
	if r, _ := b.post("/admin/account/2fa/confirm", url.Values{"code": {"000000"}}); !strings.Contains(r.Header.Get("Location"), "err.totp") {
		t.Fatalf("wrong enrolment code accepted: %s", r.Header.Get("Location"))
	}
	code, _ := admin.TOTPCode(secret, e.clock.now())
	if r, _ := b.post("/admin/account/2fa/confirm", url.Values{"code": {code}}); !strings.Contains(r.Header.Get("Location"), "ok.2fa_on") {
		t.Fatalf("enable: %s", r.Header.Get("Location"))
	}
	a, _ := e.q.GetAdminByEmail(context.Background(), "ops@example.uz")
	if !a.TotpEnabled || bytes.Contains(a.TotpSecretEnc, []byte(secret)) {
		t.Fatal("2FA not enabled or secret stored in plaintext")
	}

	// New login: password alone gives only an MFA-pending session.
	e.clock.add(time.Minute)
	b2 := e.browser()
	r := b2.login("ops@example.uz", testPassword)
	if !strings.HasPrefix(r.Header.Get("Location"), "/admin/login/totp") {
		t.Fatalf("expected totp step, got %s", r.Header.Get("Location"))
	}
	if r, _ := b2.get("/admin/"); r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), "/admin/login") {
		t.Fatalf("pending session reached overview: %d", r.StatusCode)
	}
	_, totpPage := b2.get("/admin/login/totp")
	if strings.Contains(totpPage, "/admin/logout") || strings.Contains(totpPage, "ops@example.uz") || strings.Contains(totpPage, `class="nav"`) {
		t.Fatal("MFA-pending page shows navigation or account data")
	}
	tok := formCSRF(totpPage)
	if r, _ := b2.do(http.MethodPost, "/admin/login/totp", url.Values{"_csrf": {tok}, "code": {"123456"}}, nil); r.StatusCode != 401 {
		t.Fatalf("wrong code: %d", r.StatusCode)
	}
	code, _ = admin.TOTPCode(secret, e.clock.now())
	r, _ = b2.do(http.MethodPost, "/admin/login/totp", url.Values{"_csrf": {tok}, "code": {code}}, nil)
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/admin/" {
		t.Fatalf("correct code: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := b2.get("/admin/"); r.StatusCode != 200 {
		t.Fatalf("after 2FA: %d", r.StatusCode)
	}

	// Replay: the same code (same time step) can't be used for another login.
	b3 := e.browser()
	b3.login("ops@example.uz", testPassword)
	_, totpPage = b3.get("/admin/login/totp")
	if r, _ := b3.do(http.MethodPost, "/admin/login/totp", url.Values{"_csrf": {formCSRF(totpPage)}, "code": {code}}, nil); r.StatusCode != 401 {
		t.Fatalf("replayed code accepted: %d", r.StatusCode)
	}
	if !contains(e.auditActions(), "login.totp_replay") {
		t.Fatal("replay not audited")
	}
	// The MFA-pending session itself expires after 5 minutes.
	e.clock.add(6 * time.Minute)
	if r, _ := b3.get("/admin/login/totp"); !strings.HasPrefix(r.Header.Get("Location"), "/admin/login") {
		t.Fatalf("pending session outlived its window: %s", r.Header.Get("Location"))
	}

	// "Back" on the code step needs the session's CSRF token, ends the pending session on the
	// server (its old cookie is worthless) and keeps ?next. A full session posting it stays signed in.
	b4 := e.browser()
	b4.login("ops@example.uz", testPassword)
	_, totpPage = b4.get("/admin/login/totp")
	if !strings.Contains(totpPage, `action="/admin/login/cancel"`) {
		t.Fatal("the code step has no way back")
	}
	if r, _ := b4.do(http.MethodPost, "/admin/login/cancel", url.Values{"_csrf": {strings.Repeat("0", 64)}}, nil); r.StatusCode != http.StatusForbidden {
		t.Fatalf("cancel with a wrong token: %d", r.StatusCode)
	}
	pending := *b4.cookies["__Host-ms_admin"]
	r, _ = b4.do(http.MethodPost, "/admin/login/cancel", url.Values{"_csrf": {formCSRF(totpPage)}, "next": {"/admin/videos"}}, nil)
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/admin/login?next=%2Fadmin%2Fvideos" || b4.cookies["__Host-ms_admin"] != nil {
		t.Fatalf("cancel: %d %s, cookie kept: %v", r.StatusCode, r.Header.Get("Location"), b4.cookies["__Host-ms_admin"] != nil)
	}
	b4.cookies["__Host-ms_admin"] = &pending
	if r, _ := b4.get("/admin/login/totp"); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/admin/login" {
		t.Fatalf("cancelled session still pending: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	_, page = b2.get("/admin/account")
	if r, _ := b2.do(http.MethodPost, "/admin/login/cancel", url.Values{"_csrf": {formCSRF(page)}}, nil); r.Header.Get("Location") != "/admin/login" {
		t.Fatalf("cancel with a full session: %s", r.Header.Get("Location"))
	}
	if r, _ := b2.get("/admin/"); r.StatusCode != 200 {
		t.Fatalf("a full session was ended by cancel: %d", r.StatusCode)
	}

	// Disable needs password + code.
	e.clock.add(time.Minute)
	code, _ = admin.TOTPCode(secret, e.clock.now())
	if r, _ := b2.post("/admin/account/2fa/disable", url.Values{"password": {"wrong"}, "code": {code}}); !strings.Contains(r.Header.Get("Location"), "err.totp") {
		t.Fatal("disabled without password")
	}
	if r, _ := b2.post("/admin/account/2fa/disable", url.Values{"password": {testPassword}, "code": {code}}); !strings.Contains(r.Header.Get("Location"), "ok.2fa_off") {
		t.Fatalf("disable: %s", r.Header.Get("Location"))
	}
}

// TestDisable2FAGuarded: turning 2FA off is guarded as sign-in is: a code works once, wrong answers
// count towards the account lockout (which ends the session), and the IP's attempt budget applies.
func TestDisable2FAGuarded(t *testing.T) {
	enable := func(t *testing.T, e *env, b *browser) string {
		t.Helper()
		_, page := b.post("/admin/account/2fa/start", nil)
		m := keyRe.FindStringSubmatch(page)
		if m == nil {
			t.Fatal("no TOTP key shown")
		}
		secret := strings.ReplaceAll(m[1], " ", "")
		code, _ := admin.TOTPCode(secret, e.clock.now())
		if r, _ := b.post("/admin/account/2fa/confirm", url.Values{"code": {code}}); !strings.Contains(r.Header.Get("Location"), "ok.2fa_on") {
			t.Fatalf("enable: %s", r.Header.Get("Location"))
		}
		return secret
	}
	disable := func(t *testing.T, b *browser, password, code string) string {
		t.Helper()
		r, _ := b.post("/admin/account/2fa/disable", url.Values{"password": {password}, "code": {code}})
		return r.Header.Get("Location")
	}
	enabled := func(e *env) bool {
		a, _ := e.q.GetAdminByEmail(context.Background(), "ops@example.uz")
		return a.TotpEnabled
	}

	t.Run("replay and lockout", func(t *testing.T) {
		e := newEnv(t, func(c *admin.Config) { c.LockoutFailures = 3; c.LockoutDuration = 15 * time.Minute })
		e.createAdmin("ops@example.uz")
		b := e.browser()
		b.login("ops@example.uz", testPassword)
		secret := enable(t, e, b)
		// the code that just turned 2FA on cannot turn it off (same time step)
		used, _ := admin.TOTPCode(secret, e.clock.now())
		if loc := disable(t, b, testPassword, used); !strings.Contains(loc, "err.totp") || !enabled(e) {
			t.Fatalf("replayed code: %s, 2FA on: %v", loc, enabled(e))
		}
		// two wrong passwords more make three failures: the account locks and the session ends
		e.clock.add(time.Minute)
		fresh, _ := admin.TOTPCode(secret, e.clock.now())
		for range 2 {
			if loc := disable(t, b, "not the password", fresh); !strings.Contains(loc, "err.totp") {
				t.Fatalf("wrong password: %s", loc)
			}
		}
		if r, _ := b.get("/admin/account"); r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), "/admin/login") {
			t.Fatalf("session after the lockout: %d %s", r.StatusCode, r.Header.Get("Location"))
		}
		if a, _ := e.q.GetAdminByEmail(context.Background(), "ops@example.uz"); a.LockedUntil == nil || !a.TotpEnabled {
			t.Fatalf("locked: %v, 2FA on: %v", a.LockedUntil != nil, a.TotpEnabled)
		}
		if acts := e.auditActions(); !contains(acts, "account.locked") || !contains(acts, "login.failure") {
			t.Fatalf("audit: %v", acts)
		}
	})

	t.Run("attempt budget of the IP", func(t *testing.T) {
		e := newEnv(t, func(c *admin.Config) { c.LockoutFailures = 1000 })
		e.createAdmin("ops@example.uz")
		b := e.browser()
		b.login("ops@example.uz", testPassword) // one attempt of the IP's ten
		secret := enable(t, e, b)
		e.clock.add(time.Minute)
		code, _ := admin.TOTPCode(secret, e.clock.now())
		for range 9 {
			disable(t, b, "not the password", code)
		}
		if loc := disable(t, b, testPassword, code); !strings.Contains(loc, "err.rate") || !enabled(e) || b.last.Header.Get("Retry-After") == "" {
			t.Fatalf("over the budget: %s, 2FA on: %v, Retry-After %q", loc, enabled(e), b.last.Header.Get("Retry-After"))
		}
		b.ip = "203.0.113.77" // another IP has its own budget
		if loc := disable(t, b, testPassword, code); !strings.Contains(loc, "ok.2fa_off") || enabled(e) {
			t.Fatalf("from another IP: %s", loc)
		}
	})
}

func TestRequire2FAConfig(t *testing.T) {
	e := newEnv(t, func(c *admin.Config) { c.Require2FA = true })
	e.createAdmin("ops@example.uz")
	b := e.browser()
	b.login("ops@example.uz", testPassword)
	r, _ := b.get("/admin/videos")
	if !strings.HasPrefix(r.Header.Get("Location"), "/admin/account") {
		t.Fatalf("admin without 2FA reached videos: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := b.get("/admin/account"); r.StatusCode != 200 {
		t.Fatalf("account page: %d", r.StatusCode)
	}
}

func TestSessionExpiry(t *testing.T) {
	e := newEnv(t, func(c *admin.Config) { c.SessionIdle = 30 * time.Minute; c.SessionMax = 2 * time.Hour })
	e.createAdmin("ops@example.uz")
	b := e.browser()
	b.login("ops@example.uz", testPassword)

	// Idle timeout.
	e.clock.add(31 * time.Minute)
	r, _ := b.get("/admin/")
	if r.StatusCode != http.StatusSeeOther || !strings.Contains(r.Header.Get("Location"), "session_expired") {
		t.Fatalf("idle session still valid: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM admin_sessions").Scan(&n)
	if n != 0 {
		t.Fatalf("expired session not deleted: %d", n)
	}

	// Absolute lifetime: activity every 20 min keeps it alive only until SessionMax.
	b.login("ops@example.uz", testPassword)
	for i := 0; i < 5; i++ { // 100 min of activity
		e.clock.add(20 * time.Minute)
		if _, err := e.pool.Exec(context.Background(), "UPDATE admin_sessions SET last_seen_at = $1", e.clock.now()); err != nil {
			t.Fatal(err)
		}
		if r, _ := b.get("/admin/"); r.StatusCode != 200 {
			t.Fatalf("active session dropped at step %d: %d", i, r.StatusCode)
		}
	}
	e.clock.add(25 * time.Minute) // past 2 h total, idle only 25 min
	if _, err := e.pool.Exec(context.Background(), "UPDATE admin_sessions SET last_seen_at = $1", e.clock.now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if r, _ := b.get("/admin/"); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("session outlived absolute lifetime: %d", r.StatusCode)
	}
}

// adminRoutes lists every route of the admin router with {params} filled in.
func (e *env) adminRoutes() [][2]string {
	var out [][2]string
	_ = chi.Walk(e.routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := "/admin" + strings.TrimSuffix(strings.ReplaceAll(route, "{id}", "00000000-0000-4000-8000-000000000000"), "/*")
		if path == "/admin" {
			path = "/admin/"
		}
		out = append(out, [2]string{method, path})
		return nil
	})
	return out
}

var publicRoutes = map[string]bool{
	"GET /admin/login": true, "POST /admin/login": true, "GET /admin/login/totp": true, "POST /admin/login/totp": true,
	"POST /admin/login/cancel": true, "GET /admin/lang": true, "GET /admin/static": true, "GET /admin/invite": true, "POST /admin/invite": true,
	"GET /admin/brand/logo": true, "GET /admin/brand/icon": true,
}

func TestAuthorizationOnEveryRoute(t *testing.T) {
	e := newEnv(t, nil)
	a := e.createAdmin("ops@example.uz")
	routes := e.adminRoutes()
	if len(routes) < 25 {
		t.Fatalf("only %d routes found", len(routes))
	}
	anon := e.browser()
	// MFA-pending session (password ok, TOTP missing).
	secret, _ := admin.NewTOTPSecret()
	sealed, _ := e.sealer.Seal(secret, "admin-totp:"+a.ID)
	_ = e.q.SetAdminTOTP(context.Background(), db.SetAdminTOTPParams{ID: a.ID, TotpSecretEnc: sealed, TotpEnabled: true})
	pending := e.browser()
	pending.ip = "203.0.113.50"
	pending.login("ops@example.uz", testPassword)
	if pending.cookies["__Host-ms_admin"] == nil {
		t.Fatal("no pending session")
	}
	checked := 0
	for _, rt := range routes {
		key := rt[0] + " " + rt[1]
		if publicRoutes[key] {
			continue
		}
		for name, b := range map[string]*browser{"anonymous": anon, "mfa-pending": pending} {
			r, body := b.do(rt[0], rt[1], url.Values{"x": {"1"}}, nil)
			ok := false
			switch rt[0] {
			case http.MethodGet:
				ok = r.StatusCode == http.StatusSeeOther && strings.HasPrefix(r.Header.Get("Location"), "/admin/login")
			default:
				ok = r.StatusCode == http.StatusForbidden
			}
			if !ok {
				t.Errorf("%s %s as %s: %d %s %.80s", rt[0], rt[1], name, r.StatusCode, r.Header.Get("Location"), body)
			}
			checked++
		}
	}
	t.Logf("checked %d (route, identity) pairs", checked)
}

func TestCSRFOnEveryStateChangingRoute(t *testing.T) {
	e := newEnv(t, nil)
	e.createAdmin("ops@example.uz")
	b := e.browser()
	b.login("ops@example.uz", testPassword)
	_, page := b.get("/admin/account")
	good := formCSRF(page)
	n := 0
	for _, rt := range e.adminRoutes() {
		if rt[0] != http.MethodPost || publicRoutes[rt[0]+" "+rt[1]] {
			continue
		}
		n++
		cases := []struct {
			name string
			form url.Values
			hdr  map[string]string
		}{
			{"no token", url.Values{}, nil},
			{"wrong token", url.Values{"_csrf": {strings.Repeat("0", 64)}}, nil},
			{"right token, cross-site fetch", url.Values{"_csrf": {good}}, map[string]string{"Sec-Fetch-Site": "cross-site"}},
			{"right token, foreign origin", url.Values{"_csrf": {good}}, map[string]string{"Origin": "https://evil.example"}},
		}
		for _, c := range cases {
			if r, _ := b.do(http.MethodPost, rt[1], c.form, c.hdr); r.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s (%s): %d", rt[1], c.name, r.StatusCode)
			}
		}
	}
	if n < 15 {
		t.Fatalf("only %d POST routes", n)
	}
	// Header variant (htmx) is accepted; the session survived all the rejected requests.
	r, _ := b.do(http.MethodPost, "/admin/logout", nil, map[string]string{"X-CSRF-Token": good, "Sec-Fetch-Site": "same-origin"})
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout with header token: %d", r.StatusCode)
	}
}

func TestPagesEndToEnd(t *testing.T) {
	e := newEnv(t, nil)
	e.createAdmin("ops@example.uz")
	b := e.browser()
	b.login("ops@example.uz", testPassword)
	ctx := context.Background()

	// Tenants: create, update, logo.
	r, _ := b.post("/admin/tenants", url.Values{"name": {"MyRobo"}, "domains": {"myrobo.uz\n*.myrobo.uz"},
		"max_upload_gb": {"2"}, "max_duration_min": {"120"}, "quota_gb": {"100"}})
	loc := r.Header.Get("Location")
	tid := strings.TrimPrefix(strings.Split(loc, "?")[0], "/admin/tenants/")
	if r.StatusCode != http.StatusSeeOther || len(tid) != 36 {
		t.Fatalf("create tenant: %d %s", r.StatusCode, loc)
	}
	if r, _ := b.post("/admin/tenants", url.Values{"name": {"x"}, "domains": {"bad; domain"}, "max_upload_gb": {"1"}, "max_duration_min": {"1"}, "quota_gb": {"1"}}); !strings.Contains(r.Header.Get("Location"), "err.invalid") {
		t.Fatal("invalid domain accepted")
	}
	b.post("/admin/tenants/"+tid, url.Values{"name": {"MyRobo LMS"}, "domains": {"myrobo.uz"},
		"max_upload_gb": {"3"}, "max_duration_min": {"60"}, "quota_gb": {"200"}})
	tn, _ := e.q.GetTenant(ctx, tid)
	if tn.Name != "MyRobo LMS" || tn.MaxUploadBytes != 3<<30 || tn.MaxDurationSeconds != 3600 || len(tn.AllowedDomains) != 1 {
		t.Fatalf("update: %+v", tn)
	}
	_, page := b.get("/admin/tenants/" + tid)
	if !strings.Contains(page, "MyRobo LMS") {
		t.Fatal("tenant page")
	}
	// logo (multipart)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("_csrf", formCSRF(page))
	_ = mw.WriteField("position", "top-left")
	_ = mw.WriteField("opacity", "0.5")
	_ = mw.WriteField("scale", "0.1")
	fw, _ := mw.CreateFormFile("logo", "logo.png")
	png, _ := io.ReadAll(mustOpen(t, "../../testdata/watermark.png"))
	_, _ = fw.Write(png)
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/admin/tenants/"+tid+"/logo", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test-IP", b.ip)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	tn, _ = e.q.GetTenant(ctx, tid)
	if tn.BurninLogoKey == nil || tn.BurninPosition != "top-left" || !strings.Contains(resp.Header.Get("Location"), "ok.logo_set") {
		t.Fatalf("logo: %s %+v", resp.Header.Get("Location"), tn)
	}
	if r, body := b.get("/admin/tenants/" + tid + "/logo.png"); r.StatusCode != 200 || !strings.HasPrefix(body, "\x89PNG") {
		t.Fatalf("logo preview: %d", r.StatusCode)
	}
	b.post("/admin/tenants/"+tid+"/logo/clear", nil)
	if tn, _ = e.q.GetTenant(ctx, tid); tn.BurninLogoKey != nil {
		t.Fatal("logo not cleared")
	}

	// API keys: create shows the key once and it authenticates; revoke disables it.
	_, page = b.post("/admin/apikeys", url.Values{"tenant_id": {tid}, "name": {"backend"}})
	key := regexp.MustCompile(`msk_[0-9a-f]{12}_[A-Za-z0-9_-]{43}`).FindString(page)
	if key == "" {
		t.Fatal("new key not shown")
	}
	authn := auth.NewAPIKeyAuthenticator(e.q)
	p, err := authn.Authenticate(ctx, key)
	if err != nil || p.TenantID != tid {
		t.Fatalf("created key doesn't authenticate: %v", err)
	}
	_, page = b.get("/admin/apikeys?tenant=" + tid)
	if strings.Contains(page, key) {
		t.Fatal("key shown again on the list page")
	}
	b.post("/admin/apikeys/"+p.APIKeyID+"/revoke", nil)
	if _, err := authn.Authenticate(ctx, key); err == nil {
		t.Fatal("revoked key still works")
	}

	// Compatibility API tokens (Phase 14): a UUID shown once, scoped, audited, revocable.
	_, page = b.post("/admin/apikeys/compat", url.Values{"tenant_id": {tid}, "name": {"lms"}, "scope": {"read", "write"}})
	ctok := regexp.MustCompile(`<code id="new-compat" class="secret">([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})</code>`).FindStringSubmatch(page)
	if ctok == nil {
		t.Fatal("new compat token not shown")
	}
	cauth := auth.NewCompatTokenAuthenticator(e.q)
	cp, err := cauth.Authenticate(ctx, ctok[1])
	if err != nil || cp.TenantID != tid || !cp.Can(auth.ScopeWrite) || cp.Can(auth.ScopeDelete) {
		t.Fatalf("compat token: %+v %v", cp, err)
	}
	var stored int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM compat_tokens WHERE token_hash = $1 AND position($2::bytea in token_hash) = 0`,
		auth.HashAPIKey(ctok[1]), []byte(ctok[1])).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("token must be stored only as its hash: %d %v", stored, err)
	}
	_, page = b.get("/admin/apikeys?tenant=" + tid)
	if strings.Contains(page, ctok[1]) || !strings.Contains(page, "lms") {
		t.Fatal("compat token shown again, or missing from the list")
	}
	if r, _ := b.post("/admin/apikeys/compat", url.Values{"tenant_id": {tid}, "scope": {"admin"}}); r.StatusCode >= 500 {
		t.Fatalf("unknown scope: %d", r.StatusCode)
	}
	b.post("/admin/apikeys/compat/"+cp.TokenID+"/revoke", nil)
	if _, err := cauth.Authenticate(ctx, ctok[1]); err == nil {
		t.Fatal("revoked compat token still works")
	}
	var audited int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_id = $1
		AND action IN ('compat_token.create', 'compat_token.revoke') AND tenant_id = $2`, cp.TokenID, tid).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("compat token create/revoke not audited: %d %v", audited, err)
	}
	// Tenant compatibility switches.
	b.post("/admin/tenants/"+tid+"/compat", url.Values{"strict_done": {"1"}})
	if tn, _ := e.q.GetTenant(ctx, tid); !tn.CompatStrictDone || tn.CompatStableHlsLink {
		t.Fatalf("compat settings: strict=%v stable=%v", tn.CompatStrictDone, tn.CompatStableHlsLink)
	}
	// The form shows the stored switches (saving it sends all three).
	if _, page = b.get("/admin/tenants/" + tid); !strings.Contains(page, `name="strict_done" value="1" checked`) ||
		strings.Contains(page, `name="stable_hls_link" value="1" checked`) || strings.Contains(page, `name="tokenless_embed" value="1" checked`) {
		t.Fatal("tenant page does not show the stored compat switches")
	}
	// HLS origin lock (Phase 18): off by default; on, then off again, each change audited with
	// the value before and after; the compat switches are left alone.
	if tn, _ := e.q.GetTenant(ctx, tid); tn.HlsOriginLock {
		t.Fatal("HLS origin lock is on by default")
	}
	b.post("/admin/tenants/"+tid+"/hls-lock", url.Values{"hls_origin_lock": {"1"}})
	if tn, _ := e.q.GetTenant(ctx, tid); !tn.HlsOriginLock || !tn.CompatStrictDone {
		t.Fatalf("lock on: lock=%v strict=%v", tn.HlsOriginLock, tn.CompatStrictDone)
	}
	if _, page = b.get("/admin/tenants/" + tid); !strings.Contains(page, `name="hls_origin_lock" value="1" checked`) {
		t.Fatal("tenant page does not show the lock as on")
	}
	b.post("/admin/tenants/"+tid+"/hls-lock", nil)
	if tn, _ := e.q.GetTenant(ctx, tid); tn.HlsOriginLock {
		t.Fatal("lock not turned off")
	}
	var lockAudit string
	if err := e.pool.QueryRow(ctx, `SELECT string_agg((details->>'from') || '>' || (details->>'to'), ',' ORDER BY id)
		FROM admin_audit_log WHERE action = 'tenant.hls_origin_lock' AND target_id = $1 AND tenant_id = $2`, tid, tid).Scan(&lockAudit); err != nil ||
		lockAudit != "false>true,true>false" {
		t.Fatalf("lock audit %q (%v), want false>true,true>false", lockAudit, err)
	}
	if r, _ := b.post("/admin/tenants/00000000-0000-4000-8000-000000000000/hls-lock", url.Values{"hls_origin_lock": {"1"}}); r.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown tenant: %d", r.StatusCode)
	}

	// Videos: a failed video with its source can be retried; list filters; detail; delete.
	v, _ := e.videos.Create(ctx, tid, "Lesson one", nil)
	_, _ = e.videos.BeginUpload(ctx, tid, v.ID, 5)
	_ = e.store.Put(ctx, storage.UploadKey(v.ID), strings.NewReader("12345"))
	_, _ = e.videos.CompleteUpload(ctx, v.ID, 5)
	_, _ = e.videos.StartProcessing(ctx, v.ID)
	_, _ = e.videos.Fail(ctx, v.ID, "not a readable media file (test)")
	_, page = b.get("/admin/videos?status=failed&q=lesson&tenant=" + tid)
	if !strings.Contains(page, "Lesson one") {
		t.Fatal("filter by status/search/tenant")
	}
	if _, page = b.get("/admin/videos?status=ready"); strings.Contains(page, "Lesson one") {
		t.Fatal("status filter ignored")
	}
	resp, page = b.do(http.MethodGet, "/admin/videos?q=lesson", nil, map[string]string{"HX-Request": "true", "HX-Target": "results"})
	if resp.StatusCode != 200 || strings.Contains(page, "<html") || !strings.Contains(page, "Lesson one") {
		t.Fatal("htmx partial")
	}
	_, page = b.get("/admin/videos/" + v.ID)
	noInlineCode(t, "video page", page)
	if !strings.Contains(page, "not a readable media file (test)") || !strings.Contains(page, "/retry") {
		t.Fatal("detail page lacks failure reason or retry")
	}
	r, _ = b.post("/admin/videos/"+v.ID+"/retry", nil)
	if got, _ := e.videos.GetAny(ctx, v.ID); got.Status != "uploaded" || !strings.Contains(r.Header.Get("Location"), "ok.retried") {
		t.Fatalf("retry: %s %s", got.Status, r.Header.Get("Location"))
	}
	r, _ = b.do(http.MethodPost, "/admin/videos/"+v.ID+"/delete", url.Values{"_csrf": {formCSRF(page)}}, map[string]string{"HX-Request": "true"})
	if loc := r.Header.Get("HX-Location"); !strings.Contains(loc, `"path":"/admin/videos`) || r.Header.Get("HX-Redirect") != "" {
		t.Fatalf("htmx delete should answer with HX-Location (no full reload): %q", loc)
	}
	if got, _ := e.videos.GetAny(ctx, v.ID); got.DeletedAt == nil {
		t.Fatal("not deleted")
	}

	// Upload: JSON endpoint creates the video and a per-video token.
	_, page = b.get("/admin/upload")
	resp, body := b.do(http.MethodPost, "/admin/upload/create", url.Values{"tenant_id": {tid}, "title": {"Up"}, "size": {"1000"}},
		map[string]string{"X-CSRF-Token": formCSRF(strings.Replace(page, `name="csrf-token" content="`, `name="_csrf" value="`, 1))})
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"upload_token":"mut.`) || !strings.Contains(body, `"upload_url":"/v1/uploads/"`) {
		t.Fatalf("upload create: %d %s", resp.StatusCode, body)
	}

	// Webhooks: resend creates a new delivery with the same event id and enqueues it.
	sealed, _ := e.sealer.Seal("whsec_x", tid)
	ep, _ := e.q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: tid, Url: "https://myrobo.uz/hook", SecretEnc: sealed, Events: []string{"video.ready"}})
	d, _ := e.q.CreateWebhookDelivery(ctx, db.CreateWebhookDeliveryParams{EndpointID: ep.ID, TenantID: tid, EventID: "11111111-1111-4111-8111-111111111111", EventType: "video.ready", Payload: []byte(`{}`)})
	if _, page = b.get("/admin/webhooks/" + ep.ID); !strings.Contains(page, "video.ready") {
		t.Fatal("deliveries page")
	}
	b.post("/admin/webhooks/deliveries/"+d.ID+"/resend", nil)
	ds, _ := e.q.AdminListDeliveries(ctx, db.AdminListDeliveriesParams{EndpointID: ep.ID, Lim: 10})
	if len(ds) != 2 || ds[0].EventID != d.EventID || ds[0].ID == d.ID {
		t.Fatalf("resend: %+v", ds)
	}

	// Every page renders, without inline code the CSP would block (checked on the pages above too).
	for _, p := range []string{"/admin/", "/admin/tenants", "/admin/tenants/" + tid, "/admin/apikeys", "/admin/upload",
		"/admin/webhooks", "/admin/webhooks/" + ep.ID, "/admin/audit", "/admin/account", "/admin/users"} {
		r, page := b.get(p)
		if r.StatusCode != 200 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
		noInlineCode(t, p, page)
	}
	for _, view := range []string{"list", "grid", "gallery", "columns"} {
		if got := b.postJSON("/admin/account/prefs", `{"view":"`+view+`"}`, b.csrf(), nil); got != http.StatusNoContent {
			t.Fatalf("view %s: %d", view, got)
		}
		r, page := b.get("/admin/videos")
		if r.StatusCode != 200 || !regexp.MustCompile(`data-view="`+view+`"[^>]*aria-pressed="true"`).MatchString(page) {
			t.Errorf("videos, %s view: %d", view, r.StatusCode)
		}
		noInlineCode(t, "/admin/videos ("+view+")", page)
	}
	if r, page := b.get("/admin/videos/00000000-0000-4000-8000-000000000000"); r.StatusCode != http.StatusNotFound {
		t.Errorf("missing video: %d", r.StatusCode)
	} else {
		noInlineCode(t, "error page", page)
	}
	// Audit log has every action, filterable.
	acts := e.auditActions()
	for _, want := range []string{"tenant.create", "tenant.update", "tenant.logo.set", "tenant.logo.clear", "apikey.create", "apikey.revoke",
		"video.retry", "video.delete", "video.upload.create", "webhook.resend"} {
		if !contains(acts, want) {
			t.Errorf("audit missing %s", want)
		}
	}
	_, page = b.get("/admin/audit?action=apikey.revoke")
	rowAction := func(a string) bool {
		return strings.Contains(page, `<code class="act">`+a+`</code>`)
	}
	if !rowAction("apikey.revoke") || rowAction("tenant.create") {
		t.Fatal("audit filter")
	}
	// English UI.
	b.do(http.MethodGet, "/admin/lang?l=en", nil, nil)
	if _, page = b.get("/admin/"); !strings.Contains(page, "Overview") {
		t.Fatal("language switch")
	}
}

// inlineCode is what the admin CSP (script-src 'self', no 'unsafe-inline') would block or what
// the pages must not carry anyway: an inline script, an event handler or a style attribute.
var inlineCode = regexp.MustCompile(`(?i)<script(?:\s[^>]*)?>\s*[^<\s]|\son[a-z]+\s*=|\sstyle\s*=`)

func noInlineCode(t *testing.T, name, page string) {
	t.Helper()
	if m := inlineCode.FindString(page); m != "" {
		t.Errorf("%s: inline code %q", name, m)
	}
}

func mustOpen(t *testing.T, path string) io.Reader {
	b, err := io.ReadAll(must(t, path))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

func itoa(i int) string { return strconv.Itoa(i) }

func must(t *testing.T, path string) io.Reader {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestThemeAndSidebar(t *testing.T) {
	e := newEnv(t, nil)
	a := e.createAdmin("theme@example.uz")
	b := e.browser()
	b.login("theme@example.uz", testPassword)

	if _, page := b.get("/admin/"); !strings.Contains(page, `data-theme="system"`) {
		t.Fatal("default theme is not system")
	}
	// fetch toggle: 204, stored per user, rendered on the next page
	_, page := b.get("/admin/")
	r, _ := b.do(http.MethodPost, "/admin/account/theme", url.Values{"theme": {"dark"}},
		map[string]string{"X-CSRF-Token": formCSRF(page), "X-Requested-With": "fetch", "Origin": e.srv.URL})
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("theme toggle: %d", r.StatusCode)
	}
	if got, _ := e.q.GetAdmin(context.Background(), a.ID); got.Theme != "dark" {
		t.Fatalf("stored theme %q", got.Theme)
	}
	if _, page := b.get("/admin/videos"); !strings.Contains(page, `data-theme="dark"`) {
		t.Fatal("dark theme not rendered")
	}
	// the Account page offers all three, the stored one pressed
	if _, page := b.get("/admin/account"); !strings.Contains(page, `value="dark" aria-pressed="true"`) ||
		!strings.Contains(page, `value="system" aria-pressed="false"`) || !strings.Contains(page, `value="light" aria-pressed="false"`) {
		t.Fatal("theme choice not rendered on the Account page")
	}
	// "System" can be chosen again (the old toggle only flipped light and dark)
	r, _ = b.do(http.MethodPost, "/admin/account/theme", url.Values{"theme": {"system"}},
		map[string]string{"X-CSRF-Token": formCSRF(page), "X-Requested-With": "fetch", "Origin": e.srv.URL})
	if got, _ := e.q.GetAdmin(context.Background(), a.ID); r.StatusCode != http.StatusNoContent || got.Theme != "system" {
		t.Fatalf("back to system: %d, stored %q", r.StatusCode, got.Theme)
	}
	// form fallback (no JS): redirect back
	if r, _ := b.post("/admin/account/theme", url.Values{"theme": {"light"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("form toggle: %d", r.StatusCode)
	}
	// only the three values are accepted
	for _, bad := range []string{"", "blue", "dark;"} {
		if r, _ := b.post("/admin/account/theme", url.Values{"theme": {bad}}); r.StatusCode != http.StatusBadRequest {
			t.Errorf("theme %q: %d", bad, r.StatusCode)
		}
	}
	// another user's theme is untouched (the user ID comes from the session only)
	other := e.createAdmin("other@example.uz")
	if got, _ := e.q.GetAdmin(context.Background(), other.ID); got.Theme != "system" {
		t.Fatalf("other user's theme changed: %q", got.Theme)
	}
	// the collapsed sidebar: ui_prefs, rendered by the server, the same in a second session
	collapsed := func(page string) bool {
		return strings.Contains(page, `class="app sb-collapsed"`) && strings.Contains(page, `aria-expanded="false"`)
	}
	if _, page := b.get("/admin/upload"); collapsed(page) || !strings.Contains(page, `aria-expanded="true"`) {
		t.Fatal("sidebar collapsed by default")
	}
	setSidebar := func(br *browser, body string) int {
		_, page := br.get("/admin/")
		return br.postJSON("/admin/account/prefs", body, formCSRF(page), map[string]string{"Origin": e.srv.URL})
	}
	if code := setSidebar(b, `{"sidebar_collapsed":true}`); code != http.StatusNoContent {
		t.Fatalf("save sidebar: %d", code)
	}
	if _, page := b.get("/admin/upload"); !collapsed(page) {
		t.Fatal("collapsed sidebar not rendered")
	}
	b2 := e.browser()
	b2.login("theme@example.uz", testPassword)
	if _, page := b2.get("/admin/videos"); !collapsed(page) {
		t.Fatal("collapsed sidebar not rendered in a second session")
	}
	for _, bad := range []string{`{"sidebar_collapsed":"yes"}`, `{"sidebar_collapsed":1}`, `{"sidebar":true}`} {
		if code := setSidebar(b, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code := setSidebar(b, `{"sidebar_collapsed":false}`); code != http.StatusNoContent {
		t.Fatalf("expand sidebar: %d", code)
	}
	if _, page := b.get("/admin/upload"); collapsed(page) {
		t.Fatal("expanded sidebar rendered collapsed")
	}
	// the previous release's cookie still collapses it (read for one release)
	b.cookies["admin_sb"] = &http.Cookie{Name: "admin_sb", Value: "1"}
	if _, page := b.get("/admin/upload"); !collapsed(page) {
		t.Fatal("legacy sidebar cookie ignored")
	}
	// anonymous: no theme change, login redirect
	anon := e.browser()
	if r, _ := anon.do(http.MethodPost, "/admin/account/theme", url.Values{"theme": {"dark"}}, nil); r.StatusCode == http.StatusNoContent {
		t.Fatal("anonymous theme change accepted")
	}
}
