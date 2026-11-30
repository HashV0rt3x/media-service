package auth

import (
	"crypto/md5" // #nosec G501 -- required by nginx secure_link; keyed with a 32+ byte secret
	"encoding/base64"
	"strconv"
	"time"
)

// SecureLinker builds playback URLs validated by nginx's secure_link module.
//
// URL layout: /hls/<token>/<expires>/<videoID>/<file>
// token = base64url(md5("<expires>:<videoID>:<secret>")), unpadded — must match the
// secure_link_md5 expression in deploy/nginx. The token lives in the *path*, so relative URIs
// inside playlists ("720p/index.m3u8", "seg_00001.m4s") inherit it automatically.
type SecureLinker struct {
	secret string
}

// NewSecureLinker returns a linker for the secret shared with nginx.
func NewSecureLinker(secret string) *SecureLinker { return &SecureLinker{secret: secret} }

// Token returns the secure_link token for videoID valid until expires.
func (s *SecureLinker) Token(videoID string, expires time.Time) string {
	exp := strconv.FormatInt(expires.Unix(), 10)
	sum := md5.Sum([]byte(exp + ":" + videoID + ":" + s.secret)) // #nosec G401 -- see import comment
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Prefix returns "/hls/<token>/<expires>/<videoID>" (no trailing slash).
func (s *SecureLinker) Prefix(videoID string, expires time.Time) string {
	return "/hls/" + s.Token(videoID, expires) + "/" + strconv.FormatInt(expires.Unix(), 10) + "/" + videoID
}
