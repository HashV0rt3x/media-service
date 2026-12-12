package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Token kinds. The kind is part of the MAC input, so a token of one kind can never be
// replayed as another.
const (
	KindUpload = "mut" // resumable upload of one video
	KindEmbed  = "met" // viewing one video in the embed player (and sending QoE beacons)
	// KindPage lets a token-less compatibility player page renew its HLS links (Phase 18): bound
	// to one video, short-lived, renewed with every refresh; IssuedAt (the first page load)
	// caps the page's total life.
	KindPage = "mpv"
)

// ErrInvalidToken covers malformed, tampered, wrong-kind and expired tokens.
var ErrInvalidToken = errors.New("invalid or expired token")

// Claims are the signed contents of a token.
type Claims struct {
	VideoID  string `json:"vid"`
	TenantID string `json:"tid"`
	ViewerID string `json:"vw,omitempty"`
	// TrackID scopes an upload token to one extra audio track of the video (Phase 13).
	TrackID string `json:"trk,omitempty"`
	// AdminID and IssuedAt (unix ms) are set on upload tokens issued by the admin panel
	// (Phase 16): such a token is checked against its user on every request and stops working
	// when the user logs out, is disabled or loses the upload permission.
	AdminID  string `json:"adm,omitempty"`
	IssuedAt int64  `json:"iat,omitempty"`
	Expires  int64  `json:"exp"`
}

// IssuedTime returns IssuedAt as time.Time (zero when unset).
func (c Claims) IssuedTime() time.Time {
	if c.IssuedAt == 0 {
		return time.Time{}
	}
	return time.UnixMilli(c.IssuedAt)
}

// ExpiresAt returns the expiry as time.Time.
func (c Claims) ExpiresAt() time.Time { return time.Unix(c.Expires, 0) }

// Signer issues and verifies HMAC-SHA256 tokens: "<kind>.<payload>.<mac>" (base64url).
type Signer struct {
	key []byte
	now func() time.Time
}

// NewSigner returns a Signer using secret (>= 32 bytes, enforced by config).
func NewSigner(secret string) *Signer {
	return &Signer{key: []byte(secret), now: time.Now}
}

func (s *Signer) mac(kind, payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(kind))
	m.Write([]byte{'.'})
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// Sign issues a token of kind for claims valid for ttl.
func (s *Signer) Sign(kind string, c Claims, ttl time.Duration) (string, Claims, error) {
	if ttl <= 0 {
		return "", Claims{}, fmt.Errorf("token ttl must be positive")
	}
	c.Expires = s.now().Add(ttl).Unix()
	b, err := json.Marshal(c)
	if err != nil {
		return "", Claims{}, fmt.Errorf("marshal claims: %w", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	sig := base64.RawURLEncoding.EncodeToString(s.mac(kind, payload))
	return kind + "." + payload + "." + sig, c, nil
}

// Verify checks the MAC, kind and expiry of tok and returns its claims.
func (s *Signer) Verify(kind, tok string) (Claims, error) {
	if len(tok) > 2048 {
		return Claims{}, ErrInvalidToken
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] != kind {
		return Claims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, s.mac(kind, parts[1])) {
		return Claims{}, ErrInvalidToken
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(b, &c); err != nil || c.VideoID == "" || c.TenantID == "" {
		return Claims{}, ErrInvalidToken
	}
	if s.now().Unix() >= c.Expires {
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}

// IsToken reports whether s has the shape of a token of kind.
func IsToken(kind, s string) bool { return strings.HasPrefix(s, kind+".") }

// WithClock returns a copy of s using now as its clock (tests, token pre-dating).
func (s *Signer) WithClock(now func() time.Time) *Signer {
	return &Signer{key: s.key, now: now}
}
