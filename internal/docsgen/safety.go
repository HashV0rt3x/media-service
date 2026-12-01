package docsgen

import (
	"bytes"
	"fmt"
	"regexp"
)

// unsafePatterns must never appear in the published page: internal hosts and ports, local
// paths, deployment and backup details, real-looking credentials. Placeholders
// (media.example.com, YOUR_API_KEY, …) are what the page uses instead.
var unsafePatterns = []struct {
	re   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`(?i)\blocalhost\b`), "localhost"},
	{regexp.MustCompile(`\b127\.\d+\.\d+\.\d+\b|\b10\.\d+\.\d+\.\d+\b|\b192\.168\.\d+\.\d+\b|\b172\.(1[6-9]|2\d|3[01])\.\d+\.\d+\b`), "private IP address"},
	{regexp.MustCompile(`:(8000|8080|8443|9090|5432|55432|18080|3000)\b`), "internal port"},
	{regexp.MustCompile(`/home/|/srv/|/data/media|/var/lib/|/run/secrets|\.env\b`), "local path or secret file"},
	{regexp.MustCompile(`(?i)\b(restic|backup|pg_dump|swarm secret|docker compose|podman|SECURE_LINK_SECRET|TOKEN_SECRET|WEBHOOK_ENCRYPTION_KEY|DATABASE_URL)\b`), "deployment internals"},
	{regexp.MustCompile(`msk_[0-9a-f]{12}_[A-Za-z0-9_-]{43}`), "an API key"},
	{regexp.MustCompile(`whsec_[A-Za-z0-9_-]{20,}`), "a webhook secret"},
	{regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`), "a real-looking v4 UUID (use the documented sample ids)"},
	{regexp.MustCompile(`(?i)\b(myrobo|universalbank)\b|kinescope\.io/(?:embed/)?(?:[0-9]{6,}|[0-9A-Za-z-]{20,})`), "a customer or real resource"},
	{regexp.MustCompile(`(?i)<script[^>]*\bsrc=|<link[^>]*\bhref=|@import|url\(\s*["']?https?:`), "an external resource"},
	{regexp.MustCompile(`(?i)\sstyle=|\son[a-z]+=`), "an inline style or event handler attribute (CSP)"},
}

// sampleUUIDs are the only UUIDs the page may contain (documented examples).
var sampleUUIDs = regexp.MustCompile(`3f2b6c1e-8a4d-4f0b-9c7e-2d5a1b6e9f30`)

// CheckSafe rejects a page that contains anything of unsafePatterns, or more than one <style> or
// <script> element (the CSP of /docs allows exactly one of each, by hash).
func CheckSafe(page []byte) error {
	body := sampleUUIDs.ReplaceAll(page, []byte("SAMPLE-UUID"))
	for _, p := range unsafePatterns {
		if loc := p.re.FindIndex(body); loc != nil {
			start, end := max(loc[0]-60, 0), min(loc[1]+60, len(body))
			return fmt.Errorf("page contains %s: …%s…", p.what, body[start:end])
		}
	}
	if n := bytes.Count(page, []byte("<style")); n != 1 {
		return fmt.Errorf("page must contain exactly one <style>, has %d", n)
	}
	if n := bytes.Count(page, []byte("<script")); n != 1 {
		return fmt.Errorf("page must contain exactly one <script>, has %d", n)
	}
	return nil
}
