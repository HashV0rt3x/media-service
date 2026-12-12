package admin_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func (b *browser) postJSON(path, body, csrf string, hdr map[string]string) int {
	b.e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-IP", b.ip)
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestUIPrefsEndpoint(t *testing.T) {
	e := newEnv(t, nil)
	e.createAdmin("a@x.uz")
	e.createAdmin("b@x.uz")
	a, b := e.browser(), e.browser()
	a.login("a@x.uz", testPassword)
	b.ip = "198.51.100.7"
	b.login("b@x.uz", testPassword)
	tok := a.csrf()
	stored := func(email string) string {
		var s string
		if err := e.pool.QueryRow(context.Background(), `SELECT ui_prefs::text FROM admins WHERE email = $1`, email).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	cases := []struct {
		name string
		body string
		csrf string
		hdr  map[string]string
		want int
	}{
		{"valid", `{"view":"grid","sort":"size","sort_dir":"desc"}`, tok, nil, http.StatusNoContent},
		{"expand folder", `{"expand":"00000000-0000-4000-8000-000000000001"}`, tok, nil, http.StatusNoContent},
		{"no csrf", `{"view":"list"}`, "", nil, http.StatusForbidden},
		{"other user's csrf", `{"view":"list"}`, b.csrf(), nil, http.StatusForbidden},
		{"cross-site", `{"view":"list"}`, tok, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"form body", `view=list`, tok, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		{"unknown key", `{"view":"list","html":"<b>x</b>"}`, tok, nil, http.StatusBadRequest},
		{"bad value", `{"view":"<img src=x onerror=alert(1)>"}`, tok, nil, http.StatusBadRequest},
		{"over 16 KB", `{"view":"list"` + strings.Repeat(" ", 16<<10) + `}`, tok, nil, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := a.postJSON("/admin/account/prefs", tc.body, tc.csrf, tc.hdr); got != tc.want {
				t.Fatalf("status %d, want %d", got, tc.want)
			}
		})
	}
	// Only the valid updates were stored, merged, and only for this user.
	got := stored("a@x.uz")
	for _, want := range []string{`"view": "grid"`, `"sort": "size"`, `"sort_dir": "desc"`, `"expanded_folders": ["AAAAAAAAQACAAAAAAAAAAQ"]`} {
		if !strings.Contains(got, want) {
			t.Fatalf("stored prefs %s lack %s", got, want)
		}
	}
	if strings.Contains(got, "<") || strings.Contains(got, "html") {
		t.Fatalf("rejected input stored: %s", got)
	}
	if s := stored("b@x.uz"); s != "{}" {
		t.Fatalf("other user's prefs changed: %s", s)
	}
	// The database refuses an oversized document even if Go did not.
	if _, err := e.pool.Exec(context.Background(), `UPDATE admins SET ui_prefs = jsonb_build_object('view', repeat('x', 17000)) WHERE email = 'b@x.uz'`); err == nil {
		t.Fatal("DB accepted a 17 KB ui_prefs")
	}
	// A tampered stored document never breaks or leaks into the page: defaults are used.
	if _, err := e.pool.Exec(context.Background(), `UPDATE admins SET ui_prefs = '{"view":"<script>x</script>"}' WHERE email = 'b@x.uz'`); err != nil {
		t.Fatal(err)
	}
	if r, page := b.get("/admin/videos"); r.StatusCode != http.StatusOK || strings.Contains(page, "<script>x</script>") {
		t.Fatalf("videos page with tampered prefs: %d", r.StatusCode)
	}
}
