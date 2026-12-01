// Package playerassets embeds the player page template and its static assets
// (hls.js 1.7.4 from npm, integrity sha512-3GlxGdPvT2YHvQYOt+yOzT/DEior/qJVNIylHA77kgeoBTdQQqi70GwefNEUmHQeNGyjC8U62+bruqW/Tpm+tg==).
package playerassets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
)

//go:embed hls.min.js player.js player.css embed-sdk.js compat-player.js iframe-api.js
var static embed.FS

//go:embed embed.html error.html compat.html
var pages embed.FS

// Static holds files served under /embed/assets/.
var Static fs.FS = static

// Templates are the player and error pages.
var Templates = template.Must(template.ParseFS(pages, "embed.html", "error.html", "compat.html"))

// IframeAPI is the IFrame API script served by the compatibility player host
// (/latest/iframe.player.js).
func IframeAPI() ([]byte, error) { return static.ReadFile("iframe-api.js") }

// Version is a short content hash used to bust caches of the static assets.
var Version = func() string {
	h := sha256.New()
	for _, n := range []string{"hls.min.js", "player.js", "player.css", "embed-sdk.js", "compat-player.js", "iframe-api.js"} {
		b, _ := static.ReadFile(n)
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}()
