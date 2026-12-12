// Package playlinktest checks the answers of the link refresh endpoints in tests.
package playlinktest

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/playlink"
)

// AppleCoreMedia is the User-Agent of native HLS playback on iOS and Safari, which sends no
// Fetch Metadata headers: the client a refresh endpoint might be tempted to hand an app link.
const AppleCoreMedia = "AppleCoreMedia/1.0.0.21A329 (iPhone; U; CPU OS 17_0 like Mac OS X; en_us)"

// Decode parses a refresh answer.
func Decode(t testing.TB, body []byte) playlink.Link {
	t.Helper()
	var l playlink.Link
	if err := json.Unmarshal(body, &l); err != nil {
		t.Fatalf("refresh answer %s: %v", body, err)
	}
	return l
}

// Check verifies that l is a correctly signed page link of videoID — locked with the origin
// lock on, open otherwise, never an app link — that expires within maxLife of now (the server's
// clock), and returns its expiry.
func Check(t testing.TB, links *auth.SecureLinker, l playlink.Link, videoID string, lock bool, now time.Time, maxLife time.Duration) time.Time {
	t.Helper()
	// /hls/<token>/<expires>/[l/|a/]<videoID>
	parts := strings.Split(l.Prefix, "/")
	if len(parts) < 5 || parts[0] != "" || parts[1] != "hls" || parts[len(parts)-1] != videoID {
		t.Fatalf("prefix %q is not a link of %s", l.Prefix, videoID)
	}
	if strings.Contains(l.Prefix, "/a/") {
		t.Fatalf("prefix %q is an app link", l.Prefix)
	}
	sec, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		t.Fatalf("prefix %q: expiry: %v", l.Prefix, err)
	}
	exp := time.Unix(sec, 0)
	if want := links.PrefixFor(videoID, exp, auth.PageLinkMode(lock)); l.Prefix != want {
		t.Fatalf("lock %v: prefix %q, want %q", lock, l.Prefix, want)
	}
	left := exp.Sub(now)
	if l.ExpiresIn <= 0 || time.Duration(l.ExpiresIn)*time.Second > maxLife || left > maxLife+time.Second ||
		(left-time.Duration(l.ExpiresIn)*time.Second).Abs() > 2*time.Second {
		t.Fatalf("prefix %q expires in %d s (%v left), want at most %v", l.Prefix, l.ExpiresIn, left, maxLife)
	}
	return exp
}
