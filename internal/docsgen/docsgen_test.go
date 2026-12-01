package docsgen

import (
	"bytes"
	"encoding/json"
	"html"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(self), "..", "..")
}

func build(t *testing.T) []byte {
	t.Helper()
	page, err := Build(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// The page is generated deterministically and passes its own safety gate.
func TestBuildDeterministicAndSafe(t *testing.T) {
	a, b := build(t), build(t)
	if !bytes.Equal(a, b) {
		t.Fatal("two builds differ")
	}
	if err := CheckSafe(a); err != nil {
		t.Fatal(err)
	}
}

// Every operation of both specs has an anchor in both languages and exactly one runnable example.
func TestEveryOperationDocumented(t *testing.T) {
	page := string(build(t))
	ops := regexp.MustCompile(`<article class="endpoint" id="(op-[a-z]+-[A-Za-z0-9]+)">`).FindAllStringSubmatch(page, -1)
	if len(ops) < 60 {
		t.Fatalf("only %d endpoint anchors", len(ops))
	}
	for _, m := range ops {
		if !strings.Contains(page, `id="en-`+m[1]+`"`) {
			t.Errorf("%s has no English twin", m[1])
		}
	}
	seen := map[string]int{}
	for _, m := range regexp.MustCompile(`data-run="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		var meta runMeta
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &meta); err != nil {
			t.Fatal(err)
		}
		if meta.Expect < 100 || meta.Expect > 599 {
			t.Errorf("%s: expect %d", meta.ID, meta.Expect)
		}
		seen[meta.ID]++
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s runs %d times", id, n)
		}
	}
	for _, m := range ops {
		parts := strings.SplitN(strings.TrimPrefix(m[1], "op-"), "-", 2)
		if seen[parts[0]+"."+parts[1]] != 1 {
			t.Errorf("%s has no runnable example", m[1])
		}
	}
}

func TestCheckSafeRejects(t *testing.T) {
	ok := "<html><style>a{}</style><p>https://media.example.com YOUR_API_KEY 3f2b6c1e-8a4d-4f0b-9c7e-2d5a1b6e9f30</p><script>x()</script></html>"
	if err := CheckSafe([]byte(ok)); err != nil {
		t.Fatalf("clean page rejected: %v", err)
	}
	for _, bad := range []string{
		"http://localhost/v1", "http://127.0.0.2/x", "10.0.0.5", "192.168.1.10", "172.20.0.3",
		"https://media.example.com:18080/", "postgres on :5432", "/home/user/media", "/run/secrets/key",
		"cp .env", "restic snapshots", "SECURE_LINK_SECRET=", "DATABASE_URL",
		"msk_0123456789ab_" + strings.Repeat("A", 43), "whsec_" + strings.Repeat("x", 24),
		"0b9e8c3a-1d2f-4e5a-8b7c-6d5e4f3a2b1c", "MyRobo LMS", "https://kinescope.io/embed/123456789",
		`<script src="https://cdn.example/x.js"></script>`, `<link href="https://fonts.example/a.css">`,
		"@import 'x.css'", `background:url("https://x.example/a.png")`, `<p style="color:red">`, `<img onerror=x>`,
		"<style>b{}</style>", "<script>y()</script>",
	} {
		page := strings.Replace(ok, "<p>", "<p>"+bad+" ", 1)
		if err := CheckSafe([]byte(page)); err == nil {
			t.Errorf("not rejected: %q", bad)
		}
	}
}

func TestCommandBuilder(t *testing.T) {
	for _, c := range []struct {
		e            Example
		method, path string
		want         string
	}{
		{Example{ID: "native.getVideo", Params: map[string]string{"id": "VIDEO_ID"}}, "GET", "/v1/videos/{id}",
			`curl "{{BASE_URL}}/v1/videos/{{VIDEO_ID}}" \` + "\n" + `  -H "Authorization: Bearer {{API_KEY}}"`},
		{Example{ID: "compat.list", Query: "status[]=done"}, "GET", "/v1/videos",
			`curl -g "{{COMPAT_API}}/v1/videos?status[]=done" \` + "\n" + `  -H "Authorization: Bearer {{COMPAT_TOKEN}}"`},
		{Example{ID: "native.createVideo", JSON: map[string]any{"title": "Dars 1"}}, "POST", "/v1/videos",
			`curl -X POST "{{BASE_URL}}/v1/videos" \` + "\n" + `  -H "Authorization: Bearer {{API_KEY}}" \` + "\n" +
				`  -H "Content-Type: application/json" \` + "\n" + `  -d '{"title":"Dars 1"}'`},
		{Example{ID: "native.tusHead", Head: true, Auth: "none", URL: "{{UPLOAD_URL}}"}, "HEAD", "",
			`curl -I "{{UPLOAD_URL}}"`},
	} {
		got, err := c.e.Command(c.method, c.path)
		if err != nil || got != c.want {
			t.Errorf("%s:\n got %q (%v)\nwant %q", c.e.ID, got, err, c.want)
		}
	}
	if _, err := (Example{ID: "x", JSON: map[string]any{"a": "it's"}}).Command("POST", "/v1/x"); err == nil {
		t.Error("single quote in a JSON body accepted")
	}
	if _, err := (Example{ID: "x"}).Command("GET", "/v1/videos/{id}"); err == nil {
		t.Error("missing path parameter accepted")
	}
}

// Placeholders are escaped and become "Try it" spans; nothing else turns into markup.
func TestCodeHTMLEscapes(t *testing.T) {
	got := codeHTML(`curl "{{BASE_URL}}/x?a=<b>&c" {{EVIL}}`, map[string]string{"BASE_URL": "https://media.example.com"})
	want := `curl &#34;<span class="var" data-var="BASE_URL">https://media.example.com</span>/x?a=&lt;b&gt;&amp;c&#34; <span class="var" data-var="EVIL">EVIL</span>`
	if got != want {
		t.Fatalf("got %s", got)
	}
}
