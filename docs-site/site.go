// Package docssite serves the generated customer documentation (integration.html, built by
// tools/gendocs) at /docs. The page has exactly one <style> and one <script>; the CSP allows
// only their SHA-256 hashes (no 'unsafe-inline'), no network access and no framing.
package docssite

import (
	"bytes"
	"crypto/sha256"
	_ "embed" // the generated page
	"encoding/base64"
	"fmt"
	"net/http"
)

//go:embed integration.html
var page []byte

// CSP is the Content-Security-Policy of /docs.
var CSP = func() string {
	style, err1 := inner(page, "<style>", "</style>")
	script, err2 := inner(page, "<script>", "</script>")
	if err1 != nil || err2 != nil {
		panic(fmt.Sprintf("docs-site/integration.html: %v %v", err1, err2))
	}
	return "default-src 'none'; style-src " + hash(style) + "; script-src " + hash(script) +
		"; img-src data:; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()

func inner(b []byte, open, closing string) ([]byte, error) {
	i := bytes.Index(b, []byte(open))
	if i < 0 || bytes.Count(b, []byte(open)) != 1 {
		return nil, fmt.Errorf("want exactly one %s", open)
	}
	rest := b[i+len(open):]
	j := bytes.Index(rest, []byte(closing))
	if j < 0 {
		return nil, fmt.Errorf("unterminated %s", open)
	}
	return rest[:j], nil
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// Handler serves the page.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", CSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "public, max-age=300")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(page)
	})
}
