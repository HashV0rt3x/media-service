package admin_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-service/internal/admin"
)

// The brand (Phase 19) comes from config: name in the title, the sidebar and the sign-in page,
// logo and favicon from files, served with their own strict policy. The TOTP issuer never
// follows the brand.
func TestBrandAndIssuer(t *testing.T) {
	logo := filepath.Join(t.TempDir(), "logo.svg")
	probe := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><script>parent.x=1</script><rect width="10" height="10"/></svg>`
	if err := os.WriteFile(logo, []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *admin.Config) { c.BrandName = "Sinov <i>&</i> Markaz"; c.BrandLogoFile = logo })
	e.createAdmin("ops@example.uz")
	anon := e.browser()
	_, page := anon.get("/admin/login")
	for _, want := range []string{
		"· Sinov &lt;i&gt;&amp;&lt;/i&gt; Markaz</title>",
		`<span class="brand-text">Sinov &lt;i&gt;&amp;&lt;/i&gt; Markaz</span>`,
		`<link rel="icon" href="/admin/brand/icon?v=`, `type="image/svg&#43;xml">`, // html/template writes + as &#43;
		`<img class="brand-logo" src="/admin/brand/logo?v=`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("sign-in page lacks %q", want)
		}
	}
	if strings.Contains(page, "<i>&</i>") || strings.Contains(page, "media-service") {
		t.Error("sign-in page shows the raw name or the old product name")
	}

	// Through the whole /admin stack, signed out: the panel's policy is replaced, not added to.
	for _, p := range []string{"/admin/brand/logo", "/admin/brand/icon"} {
		r, body := anon.get(p)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/svg+xml" ||
			r.Header.Values("Content-Security-Policy")[0] != "default-src 'none'; style-src 'unsafe-inline'; sandbox" ||
			len(r.Header.Values("Content-Security-Policy")) != 1 || r.Header.Get("X-Content-Type-Options") != "nosniff" ||
			r.Header.Get("Cache-Control") != "public, max-age=3600" {
			t.Errorf("%s: %d %v", p, r.StatusCode, r.Header)
		}
		if p == "/admin/brand/logo" && body != probe {
			t.Errorf("logo body %q", body)
		}
	}

	// TOTP issuer: "media-service" by default, whatever the brand; TOTP_ISSUER when set.
	b := e.browser()
	b.login("ops@example.uz", testPassword)
	_, page = b.post("/admin/account/2fa/start", nil)
	if !strings.Contains(page, "otpauth://totp/media-service:ops@example.uz?") || !strings.Contains(page, "issuer=media-service") ||
		strings.Contains(page, "issuer=Sinov") {
		t.Errorf("default issuer: %s", grep(page, "otpauth"))
	}
	e2 := newEnv(t, func(c *admin.Config) { c.BrandName = "Sinov"; c.Issuer = "Acme Media" })
	e2.createAdmin("ops@example.uz")
	b2 := e2.browser()
	b2.login("ops@example.uz", testPassword)
	_, page = b2.post("/admin/account/2fa/start", nil)
	if !strings.Contains(page, "otpauth://totp/Acme%20Media:ops@example.uz?") || !strings.Contains(page, "issuer=Acme&#43;Media") {
		t.Errorf("TOTP_ISSUER: %s", grep(page, "otpauth"))
	}
}

// grep returns the lines of s that contain sub (for failure messages).
func grep(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return strings.Join(out, "\n")
}
