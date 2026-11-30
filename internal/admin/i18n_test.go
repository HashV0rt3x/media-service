package admin

import (
	"io/fs"
	"regexp"
	"testing"

	adminassets "media-service/web/admin"
)

func TestI18nComplete(t *testing.T) {
	for k := range messages["uz"] {
		if _, ok := messages["en"][k]; !ok {
			t.Errorf("en missing %q", k)
		}
	}
	for k := range messages["en"] {
		if _, ok := messages["uz"][k]; !ok {
			t.Errorf("uz missing %q", k)
		}
	}
	// Every key used by a template exists.
	re := regexp.MustCompile(`\{\{t "([a-z0-9_.]+)"`)
	_ = fs.WalkDir(adminassets.Templates, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(adminassets.Templates, p)
		for _, m := range re.FindAllSubmatch(b, -1) {
			if _, ok := messages["uz"][string(m[1])]; !ok {
				t.Errorf("%s uses unknown key %q", p, m[1])
			}
		}
		return nil
	})
	for k := range flashKeys {
		if _, ok := messages["uz"][k]; !ok {
			t.Errorf("flash key %q has no text", k)
		}
	}
	for _, st := range []string{"created", "uploading", "uploaded", "processing", "ready", "failed"} {
		if _, ok := messages["en"]["status."+st]; !ok {
			t.Errorf("status.%s missing", st)
		}
	}
}

func TestTemplatesParse(t *testing.T) {
	if _, err := parsePages(); err != nil {
		t.Fatal(err)
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/admin/videos?q=1": "/admin/videos?q=1", "": "/admin/", "https://evil.example/admin": "/admin/",
		"//evil.example/admin": "/admin/", "/admin\\@evil": "/admin/", "/admin/login?next=x": "/admin/", "/other": "/admin/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}
