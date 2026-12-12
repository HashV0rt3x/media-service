package auth

import (
	"crypto/md5" // #nosec G501 -- required by nginx secure_link; keyed with a 32+ byte secret
	"encoding/base64"
	"strconv"
	"time"
)

// LinkMode says which clients nginx serves a signed HLS link to (Phase 18, ADR 0018). The mode is
// part of the signed string, so it cannot be changed or removed without breaking the signature.
type LinkMode string

const (
	// LinkOpen links work in any client. Tenants without the origin lock get these (the format
	// before Phase 18), and so do the Kinescope-compatible API's links.
	LinkOpen LinkMode = ""
	// LinkLocked ("l") links work only for requests our player page makes on its own origin:
	// Sec-Fetch-Site: same-origin with Sec-Fetch-Dest empty/video/audio/track (image for .jpg).
	LinkLocked LinkMode = "l"
	// LinkApp ("a") links also work for clients that send no Fetch Metadata at all (native apps,
	// players and tools). Issued only to API keys (playback-token kind "app").
	LinkApp LinkMode = "a"
)

// Valid reports whether m is one of the link modes nginx accepts.
func (m LinkMode) Valid() bool { return m == LinkOpen || m == LinkLocked || m == LinkApp }

// String names the mode for logs and audit entries: open, locked or app.
func (m LinkMode) String() string {
	switch m {
	case LinkLocked:
		return "locked"
	case LinkApp:
		return "app"
	}
	return "open"
}

// PageLinkMode is the mode of the links that pages running our player get (embed page, compat
// player page, admin previews): locked when the tenant's origin lock is on, open otherwise.
// Never LinkApp: app links are issued only to API keys (ADR 0018).
func PageLinkMode(originLock bool) LinkMode {
	if originLock {
		return LinkLocked
	}
	return LinkOpen
}

// AppLinkMode is the mode of an app link (playback-token kind "app"): LinkApp when the tenant's
// origin lock is on, open otherwise (open links already work in every client).
func AppLinkMode(originLock bool) LinkMode {
	if originLock {
		return LinkApp
	}
	return LinkOpen
}

// SecureLinker builds playback URLs validated by nginx's secure_link module.
//
// URL layout: /hls/<token>/<expires>/<videoID>/<file> (open) or
// /hls/<token>/<expires>/<mode>/<videoID>/<file> (locked "l", app "a").
// token = base64url(md5("<expires>:<videoID>:<secret>")) or md5("<expires>:<videoID>:<mode>:<secret>"),
// unpadded — must match the secure_link_md5 expression in deploy/nginx. The token lives in the
// *path*, so relative URIs inside playlists ("720p/index.m3u8", "seg_00001.m4s") inherit it.
type SecureLinker struct {
	secret string
}

// NewSecureLinker returns a linker for the secret shared with nginx.
func NewSecureLinker(secret string) *SecureLinker { return &SecureLinker{secret: secret} }

// Token returns the secure_link token of an open link to videoID valid until expires.
func (s *SecureLinker) Token(videoID string, expires time.Time) string {
	return s.TokenFor(videoID, expires, LinkOpen)
}

// TokenFor returns the secure_link token for videoID in the given mode, valid until expires.
func (s *SecureLinker) TokenFor(videoID string, expires time.Time, mode LinkMode) string {
	msg := strconv.FormatInt(expires.Unix(), 10) + ":" + videoID + ":"
	if mode != LinkOpen {
		msg += string(mode) + ":"
	}
	sum := md5.Sum([]byte(msg + s.secret)) // #nosec G401 -- see import comment
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Prefix returns the open link prefix "/hls/<token>/<expires>/<videoID>" (no trailing slash).
func (s *SecureLinker) Prefix(videoID string, expires time.Time) string {
	return s.PrefixFor(videoID, expires, LinkOpen)
}

// PrefixFor returns "/hls/<token>/<expires>/<videoID>" for an open link and
// "/hls/<token>/<expires>/<mode>/<videoID>" otherwise (no trailing slash).
func (s *SecureLinker) PrefixFor(videoID string, expires time.Time, mode LinkMode) string {
	p := "/hls/" + s.TokenFor(videoID, expires, mode) + "/" + strconv.FormatInt(expires.Unix(), 10) + "/"
	if mode != LinkOpen {
		p += string(mode) + "/"
	}
	return p + videoID
}
