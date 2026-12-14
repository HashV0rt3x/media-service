package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"media-service/internal/admin"
	"media-service/internal/db"
)

// Phase 16: upload tokens issued by the admin panel are revoked on logout, account disable,
// role downgrade to viewer, 2FA reset and session expiry; uploads in flight stop at once; the
// session keepalive extends the idle timeout only while upload bytes are moving.

// tusClient talks tus to /v1/uploads with an upload token.
type tusClient struct {
	e   *env
	tok string
	url string // upload URL once created
}

func (c *tusClient) req(method, path string, body io.Reader, hdr map[string]string) (*http.Response, string) {
	c.e.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+path, body)
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Authorization", "Bearer "+c.tok)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (c *tusClient) create(size int) int {
	c.e.t.Helper()
	r, _ := c.req(http.MethodPost, "/v1/uploads/", nil, map[string]string{"Upload-Length": strconv.Itoa(size)})
	if r.StatusCode == http.StatusCreated {
		loc, _ := url.Parse(r.Header.Get("Location"))
		c.url = loc.Path
	}
	return r.StatusCode
}

func (c *tusClient) head() (int, int64, string) {
	c.e.t.Helper()
	r, body := c.req(http.MethodHead, c.url, nil, nil)
	off, _ := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if r.StatusCode != http.StatusOK { // a HEAD answer has no body: read the error from an empty PATCH
		_, body = c.req(http.MethodPatch, c.url, strings.NewReader(""), map[string]string{
			"Content-Type": "application/offset+octet-stream", "Upload-Offset": "0"})
	}
	return r.StatusCode, off, body
}

func (c *tusClient) patch(off int64, data []byte) int {
	c.e.t.Helper()
	r, _ := c.req(http.MethodPatch, c.url, bytes.NewReader(data), map[string]string{
		"Content-Type": "application/offset+octet-stream", "Upload-Offset": strconv.FormatInt(off, 10)})
	return r.StatusCode
}

type uploadFixture struct {
	e      *env
	tenant db.Tenant
	owner  *browser // tenant_admin
	ownerA db.Admin
	user   *browser // tenant_editor who uploads
	userA  db.Admin
	csrf   string
}

func newUploadFixture(t *testing.T, mutate func(*admin.Config)) *uploadFixture {
	t.Helper()
	e := newAPIEnv(t, mutate)
	tn, err := e.q.CreateTenant(context.Background(), db.CreateTenantParams{Name: "up", AllowedDomains: []string{"up.example.uz"},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	if err != nil {
		t.Fatal(err)
	}
	f := &uploadFixture{e: e, tenant: tn}
	f.ownerA = e.createUser("owner@up.uz", admin.RoleTenantAdmin, &tn.ID)
	f.userA = e.createUser("editor@up.uz", admin.RoleTenantEditor, &tn.ID)
	f.owner, f.user = e.browser(), e.browser()
	f.owner.ip = "198.51.100.2"
	for _, b := range []struct {
		b     *browser
		email string
	}{{f.owner, "owner@up.uz"}, {f.user, "editor@up.uz"}} {
		if r := b.b.login(b.email, testPassword); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("login %s: %d", b.email, r.StatusCode)
		}
	}
	f.csrf = f.user.csrf()
	return f
}

// csrf returns the session's CSRF token (the layout's meta tag).
func (b *browser) csrf() string {
	_, page := b.get("/admin/account")
	return formCSRF(page)
}

// startUpload creates a video through the admin panel and its tus upload.
func (f *uploadFixture) startUpload(size int) (*tusClient, string) {
	f.e.t.Helper()
	r, body := f.user.do(http.MethodPost, "/admin/upload/create", url.Values{"filename": {"lesson.mp4"}, "size": {strconv.Itoa(size)}},
		map[string]string{"X-CSRF-Token": f.csrf})
	if r.StatusCode != http.StatusCreated {
		f.e.t.Fatalf("upload create: %d %s", r.StatusCode, body)
	}
	var out struct {
		VideoID     string `json:"video_id"`
		UploadToken string `json:"upload_token"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	c := &tusClient{e: f.e, tok: out.UploadToken}
	if code := c.create(size); code != http.StatusCreated {
		f.e.t.Fatalf("tus create: %d", code)
	}
	return c, out.VideoID
}

func (f *uploadFixture) ownerPost(path string, form url.Values) int {
	f.e.t.Helper()
	r, _ := f.owner.post(path, form)
	return r.StatusCode
}

func TestUploadTokenRevocation(t *testing.T) {
	cases := []struct {
		name    string
		revoke  func(f *uploadFixture)
		revoked bool
	}{
		{"logout", func(f *uploadFixture) {
			f.user.do(http.MethodPost, "/admin/logout", url.Values{"_csrf": {f.csrf}}, nil)
		}, true},
		{"account disabled", func(f *uploadFixture) {
			f.ownerPost("/admin/users/"+f.userA.ID+"/disable", nil)
		}, true},
		{"role downgraded to viewer", func(f *uploadFixture) {
			f.ownerPost("/admin/users/"+f.userA.ID+"/role", url.Values{"role": {admin.RoleTenantViewer}})
		}, true},
		{"2FA reset (sessions ended)", func(f *uploadFixture) {
			f.ownerPost("/admin/users/"+f.userA.ID+"/reset-2fa", nil)
		}, true},
		{"session idle timeout", func(f *uploadFixture) {
			f.e.clock.add(31 * time.Minute)
		}, true},
		{"tenant removed (user moved to another tenant)", func(f *uploadFixture) {
			other, err := f.e.q.CreateTenant(context.Background(), db.CreateTenantParams{Name: "other", AllowedDomains: []string{"o.example.uz"},
				MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
			if err != nil {
				f.e.t.Fatal(err)
			}
			if _, err := f.e.pool.Exec(context.Background(), `UPDATE admins SET tenant_id = $1 WHERE id = $2`, other.ID, f.userA.ID); err != nil {
				f.e.t.Fatal(err)
			}
		}, true},
		{"role upgraded to admin (still may upload)", func(f *uploadFixture) {
			f.ownerPost("/admin/users/"+f.userA.ID+"/role", url.Values{"role": {admin.RoleTenantAdmin}})
		}, false},
		{"another user logs out", func(f *uploadFixture) {
			f.owner.post("/admin/logout", nil)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadFixture(t, nil)
			c, _ := f.startUpload(1000)
			if code := c.patch(0, bytes.Repeat([]byte{1}, 100)); code != http.StatusNoContent {
				t.Fatalf("patch before: %d", code)
			}
			f.e.clock.add(time.Second)
			tc.revoke(f)
			f.e.clock.add(time.Second)
			code, _, body := c.head()
			if !tc.revoked {
				if code != http.StatusOK {
					t.Fatalf("HEAD = %d, want 200 (not revoked)", code)
				}
				if code := c.patch(100, bytes.Repeat([]byte{2}, 900)); code != http.StatusNoContent {
					t.Fatalf("patch after: %d", code)
				}
				return
			}
			if code != http.StatusUnauthorized || !strings.Contains(body, "upload_token_revoked") {
				t.Fatalf("HEAD = %d %q, want 401 upload_token_revoked", code, body)
			}
			if code := c.patch(100, bytes.Repeat([]byte{2}, 900)); code != http.StatusUnauthorized {
				t.Fatalf("PATCH after revoke = %d, want 401", code)
			}
		})
	}
}

// TestUploadRevokeInFlight: a PATCH body that is still streaming stops as soon as the user signs
// out; the bytes received so far are kept, and after signing in again a fresh token resumes
// from the server offset.
func TestUploadRevokeInFlight(t *testing.T) {
	f := newUploadFixture(t, nil)
	const size = 1 << 20
	c, vid := f.startUpload(size)

	pr, pw := io.Pipe()
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPatch, f.e.srv.URL+c.url, pr)
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Authorization", "Bearer "+c.tok)
		req.Header.Set("Content-Type", "application/offset+octet-stream")
		req.Header.Set("Upload-Offset", "0")
		req.ContentLength = size
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- -1
			return
		}
		_ = resp.Body.Close()
		done <- resp.StatusCode
	}()
	if _, err := pw.Write(bytes.Repeat([]byte{7}, 64<<10)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.e.uploads.LastProgress(f.userA.ID).IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("upload progress never recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The body now waits for more bytes. Sign out.
	f.e.clock.add(time.Second)
	f.user.do(http.MethodPost, "/admin/logout", url.Values{"_csrf": {f.csrf}}, nil)
	select {
	case code := <-done:
		if code == http.StatusNoContent {
			t.Fatalf("in-flight PATCH finished normally after logout")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight PATCH not stopped by logout")
	}
	_ = pw.CloseWithError(io.ErrClosedPipe)

	// Sign in again: a fresh token for the same video resumes from the stored offset.
	f.e.clock.add(time.Second)
	if r := f.user.login("editor@up.uz", testPassword); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("re-login: %d", r.StatusCode)
	}
	f.csrf = f.user.csrf()
	r, body := f.user.do(http.MethodPost, "/admin/upload/token", url.Values{"video_id": {vid}}, map[string]string{"X-CSRF-Token": f.csrf})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("upload/token: %d %s", r.StatusCode, body)
	}
	var out struct {
		UploadURL   string `json:"upload_url"`
		UploadToken string `json:"upload_token"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if out.UploadURL != "/v1/uploads/"+vid {
		t.Fatalf("upload_url = %q", out.UploadURL)
	}
	c2 := &tusClient{e: f.e, tok: out.UploadToken, url: out.UploadURL}
	code, off, _ := c2.head()
	if code != http.StatusOK || off <= 0 || off > 64<<10 {
		t.Fatalf("HEAD with fresh token = %d offset %d, want 200 and the bytes received before the logout", code, off)
	}
	if code := c2.patch(off, bytes.Repeat([]byte{7}, int(size-off))); code != http.StatusNoContent {
		t.Fatalf("resume PATCH: %d", code)
	}
	v, err := f.e.q.GetVideo(context.Background(), vid)
	if err != nil || v.Status != "uploaded" {
		t.Fatalf("video after resume: %v %v", v.Status, err)
	}
	// The old token stays dead; the finished upload gets no new token.
	if code, _, _ := c.head(); code != http.StatusUnauthorized {
		t.Fatalf("old token after re-login: %d", code)
	}
	if r, _ := f.user.do(http.MethodPost, "/admin/upload/token", url.Values{"video_id": {vid}}, map[string]string{"X-CSRF-Token": f.csrf}); r.StatusCode != http.StatusConflict {
		t.Fatalf("token for finished upload: %d", r.StatusCode)
	}
}

func TestUploadTokenEndpointScope(t *testing.T) {
	f := newUploadFixture(t, nil)
	_, vid := f.startUpload(10)
	// Another tenant's user cannot get a token for this video; a viewer cannot at all.
	other, _ := f.e.q.CreateTenant(context.Background(), db.CreateTenantParams{Name: "other", AllowedDomains: []string{"o.example.uz"},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	f.e.createUser("ed@other.uz", admin.RoleTenantEditor, &other.ID)
	f.e.createUser("viewer@up.uz", admin.RoleTenantViewer, &f.tenant.ID)
	for _, c := range []struct {
		email string
		want  int
	}{{"ed@other.uz", http.StatusNotFound}, {"viewer@up.uz", http.StatusForbidden}} {
		b := f.e.browser()
		b.ip = "198.51.100.9"
		b.login(c.email, testPassword)
		tok := b.csrf()
		if r, _ := b.do(http.MethodPost, "/admin/upload/token", url.Values{"video_id": {vid}}, map[string]string{"X-CSRF-Token": tok}); r.StatusCode != c.want {
			t.Fatalf("%s: %d, want %d", c.email, r.StatusCode, c.want)
		}
	}
	// No CSRF token: refused.
	if r, _ := f.user.do(http.MethodPost, "/admin/upload/token", url.Values{"video_id": {vid}}, nil); r.StatusCode != http.StatusForbidden {
		t.Fatalf("without csrf: %d", r.StatusCode)
	}
}

func keepalive(t *testing.T, b *browser, csrf string) (int, bool) {
	t.Helper()
	r, body := b.do(http.MethodPost, "/admin/session/keepalive", nil, map[string]string{"X-CSRF-Token": csrf})
	var out struct {
		Extended bool `json:"extended"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	return r.StatusCode, out.Extended
}

func signedIn(b *browser) bool {
	r, _ := b.get("/admin/videos")
	return r.StatusCode == http.StatusOK
}

func TestSessionKeepalive(t *testing.T) {
	t.Run("extends only while bytes move", func(t *testing.T) {
		f := newUploadFixture(t, nil)
		c, _ := f.startUpload(1 << 20)
		var off int64
		send := func() {
			if code := c.patch(off, bytes.Repeat([]byte{1}, 1000)); code != http.StatusNoContent {
				t.Fatalf("patch: %d", code)
			}
			off += 1000
		}
		// Bytes keep moving for 50 minutes; only the keepalive (no page requests) runs.
		for i := 0; i < 50; i++ {
			f.e.clock.add(time.Minute)
			send()
			if code, ext := keepalive(t, f.user, f.csrf); code != http.StatusOK || !ext {
				t.Fatalf("minute %d: keepalive = %d extended=%v, want 200 true", i+1, code, ext)
			}
		}
		// The upload is paused: polling the keepalive no longer extends anything …
		for i := 0; i < 29; i++ {
			f.e.clock.add(time.Minute)
			if code, ext := keepalive(t, f.user, f.csrf); code != http.StatusOK || (ext && i >= 2) {
				t.Fatalf("paused minute %d: keepalive = %d extended=%v", i+1, code, ext)
			}
		}
		// … so the idle timeout (30 min since the last extension, at minute 52) ends the session.
		f.e.clock.add(4 * time.Minute)
		if code, _ := keepalive(t, f.user, f.csrf); code != http.StatusForbidden {
			t.Fatalf("keepalive after idle timeout = %d, want 403", code)
		}
		if signedIn(f.user) {
			t.Fatal("session survived a paused upload")
		}
	})

	t.Run("keepalive polling alone does not touch the session", func(t *testing.T) {
		f := newUploadFixture(t, nil)
		ctx := context.Background()
		var before time.Time
		if err := f.e.pool.QueryRow(ctx, `SELECT last_seen_at FROM admin_sessions WHERE admin_id = $1`, f.userA.ID).Scan(&before); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 5; i++ {
			f.e.clock.add(2 * time.Minute)
			if code, ext := keepalive(t, f.user, f.csrf); code != http.StatusOK || ext {
				t.Fatalf("keepalive without uploads = %d extended=%v", code, ext)
			}
		}
		var after time.Time
		if err := f.e.pool.QueryRow(ctx, `SELECT last_seen_at FROM admin_sessions WHERE admin_id = $1`, f.userA.ID).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if !after.Equal(before) {
			t.Fatalf("last_seen_at moved from %v to %v without upload progress", before, after)
		}
	})

	t.Run("a stalled upload does not count", func(t *testing.T) {
		f := newUploadFixture(t, nil)
		c, _ := f.startUpload(1 << 20)
		f.e.clock.add(time.Minute)
		if code := c.patch(0, bytes.Repeat([]byte{1}, 1000)); code != http.StatusNoContent {
			t.Fatalf("patch: %d", code)
		}
		f.e.clock.add(3 * time.Minute) // nothing arrives for longer than the keepalive window
		if _, ext := keepalive(t, f.user, f.csrf); ext {
			t.Fatal("keepalive extended the session for a stalled upload")
		}
	})

	t.Run("12 h absolute limit is never extended", func(t *testing.T) {
		f := newUploadFixture(t, func(c *admin.Config) { c.SessionMax = time.Hour })
		ctx := context.Background()
		var expires time.Time
		if err := f.e.pool.QueryRow(ctx, `SELECT expires_at FROM admin_sessions WHERE admin_id = $1`, f.userA.ID).Scan(&expires); err != nil {
			t.Fatal(err)
		}
		c, _ := f.startUpload(1 << 20)
		var off int64
		for i := 0; i < 59; i++ {
			f.e.clock.add(time.Minute)
			if code := c.patch(off, bytes.Repeat([]byte{1}, 1000)); code != http.StatusNoContent {
				t.Fatalf("patch minute %d: %d", i+1, code)
			}
			off += 1000
			if code, ext := keepalive(t, f.user, f.csrf); code != http.StatusOK || !ext {
				t.Fatalf("minute %d: keepalive = %d %v", i+1, code, ext)
			}
		}
		var now time.Time
		if err := f.e.pool.QueryRow(ctx, `SELECT expires_at FROM admin_sessions WHERE admin_id = $1`, f.userA.ID).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if !now.Equal(expires) {
			t.Fatalf("expires_at changed: %v -> %v", expires, now)
		}
		f.e.clock.add(2 * time.Minute) // past SessionMax although bytes kept moving
		if code := c.patch(off, bytes.Repeat([]byte{1}, 1000)); code != http.StatusUnauthorized {
			t.Fatalf("patch after absolute limit = %d, want 401", code)
		}
		if code, _ := keepalive(t, f.user, f.csrf); code != http.StatusForbidden {
			t.Fatalf("keepalive after absolute limit = %d, want 403", code)
		}
	})
}

// TestUploadCreateInternalError: when the database fails while the video is created, the answer
// says only "internal error" (the error, with its SQL details, goes to the log); a refusal by the
// tenant's limits still says why.
func TestUploadCreateInternalError(t *testing.T) {
	f := newFixture(t)
	ed := f.browsers["editor-a"]
	tok := formCSRF(mustPage(ed, "/admin/account"))
	create := func(size int64) (int, string) {
		r, body := ed.do(http.MethodPost, "/admin/upload/create", url.Values{"filename": {"x.mp4"}, "size": {strconv.FormatInt(size, 10)}},
			map[string]string{"X-CSRF-Token": tok})
		return r.StatusCode, body
	}
	if code, body := create(2 << 30); code != http.StatusBadRequest || !strings.Contains(body, "exceeds the maximum allowed size") {
		t.Fatalf("over the tenant's limit: %d %s", code, body)
	}
	if _, err := f.e.pool.Exec(context.Background(), `ALTER TABLE videos ADD CONSTRAINT test_refuse_new_videos CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if code, body := create(10); code != http.StatusInternalServerError || strings.TrimSpace(body) != `{"error":"internal error"}` {
		t.Fatalf("database failure: %d %s", code, body)
	}
}
