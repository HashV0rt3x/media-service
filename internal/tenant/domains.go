// Package tenant holds tenant-level helpers such as embed domain allow-lists.
package tenant

import (
	"fmt"
	"regexp"
	"strings"
)

// hostPattern: optional "*." wildcard, DNS labels, optional port. Deliberately strict so that
// values can be placed into a Content-Security-Policy header without escaping.
var hostPattern = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(:[0-9]{1,5})?$`)

// NormalizeDomains lower-cases, strips an http(s):// scheme and trailing slash, validates and
// de-duplicates embed domains.
func NormalizeDomains(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		d = strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
		d = strings.TrimSuffix(d, "/")
		if d == "" {
			continue
		}
		if len(d) > 253 || !hostPattern.MatchString(d) {
			return nil, fmt.Errorf("invalid embed domain %q (want host, *.host or host:port)", d)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

// FrameAncestors renders the CSP frame-ancestors directive for the allowed domains.
// With no domains, embedding is denied everywhere.
func FrameAncestors(domains []string) string {
	var srcs []string
	for _, d := range domains {
		if hostPattern.MatchString(d) { // defence in depth: never emit unvalidated values
			srcs = append(srcs, d)
		}
	}
	if len(srcs) == 0 {
		return "frame-ancestors 'none'"
	}
	return "frame-ancestors " + strings.Join(srcs, " ")
}
