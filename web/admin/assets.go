// Package adminassets embeds the admin UI templates and static files (htmx 2.0.11 and
// tus-js-client 4.3.1 vendored from npm; integrity verified, see docs/PROGRESS.md Phase 10).
package adminassets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

//go:embed static
var static embed.FS

//go:embed templates/*.html
var templates embed.FS

//go:embed brand/logo.svg brand/icon.svg
var brand embed.FS

// Static is served under /admin/static/.
var Static fs.FS = static

// Templates holds the page templates.
var Templates fs.FS = templates

// Brand holds the default logo (brand/logo.svg) and icon (brand/icon.svg). They are not under
// static/: logos are served only by the brand handler, with its own strict CSP.
var Brand fs.FS = brand

// Version is a short content hash for cache busting.
var Version = func() string {
	h := sha256.New()
	_ = fs.WalkDir(static, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := static.ReadFile(p)
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}()
