// Package auth implements tenant API keys, HMAC-signed short-lived tokens (upload, embed)
// and nginx secure_link URL signing.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
)

// API key format: "msk_<prefix>_<secret>"
//   - prefix: 12 hex chars, random, stored in clear and indexed for lookup
//   - secret: 32 random bytes, base64url (43 chars)
//
// Only SHA-256(full key) is stored. Keys carry 256 bits of entropy, so a fast hash is
// appropriate (no password-style KDF needed); comparison is constant time.
const (
	apiKeyScheme    = "msk_"
	apiKeyPrefixLen = 12
	apiKeySecretLen = 43
)

// ErrUnauthorized is returned for missing, malformed, unknown or revoked credentials.
var ErrUnauthorized = errors.New("unauthorized")

// NewAPIKey generates a new key, returning the plaintext (shown once), its prefix and hash.
func NewAPIKey() (plaintext, prefix string, hash []byte, err error) {
	var p [apiKeyPrefixLen / 2]byte
	var s [32]byte
	if _, err := rand.Read(p[:]); err != nil {
		return "", "", nil, fmt.Errorf("random prefix: %w", err)
	}
	if _, err := rand.Read(s[:]); err != nil {
		return "", "", nil, fmt.Errorf("random secret: %w", err)
	}
	prefix = hex.EncodeToString(p[:])
	plaintext = apiKeyScheme + prefix + "_" + base64.RawURLEncoding.EncodeToString(s[:])
	return plaintext, prefix, HashAPIKey(plaintext), nil
}

// HashAPIKey returns SHA-256 of the full key.
func HashAPIKey(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

// ParseAPIKey extracts the lookup prefix from a well-formed key.
func ParseAPIKey(key string) (prefix string, ok bool) {
	if len(key) != len(apiKeyScheme)+apiKeyPrefixLen+1+apiKeySecretLen || !strings.HasPrefix(key, apiKeyScheme) {
		return "", false
	}
	rest := key[len(apiKeyScheme):]
	prefix, secret, found := strings.Cut(rest, "_")
	if !found || len(prefix) != apiKeyPrefixLen || len(secret) != apiKeySecretLen {
		return "", false
	}
	if _, err := hex.DecodeString(prefix); err != nil || strings.ToLower(prefix) != prefix {
		return "", false
	}
	if _, err := base64.RawURLEncoding.DecodeString(secret); err != nil {
		return "", false
	}
	return prefix, true
}

// IsAPIKey reports whether s looks like an API key (as opposed to a signed token).
func IsAPIKey(s string) bool { return strings.HasPrefix(s, apiKeyScheme) }

// Principal is an authenticated caller.
type Principal struct {
	TenantID string
	APIKeyID string // empty when authenticated with an upload token
	// VideoID restricts the principal to a single video (upload tokens).
	VideoID string
	// TrackID restricts an upload token to the file of one audio track of VideoID.
	TrackID string
}

// KeyStore is the subset of queries the authenticator needs.
type KeyStore interface {
	GetAPIKeyByPrefix(ctx context.Context, prefix string) (db.ApiKey, error)
	TouchAPIKey(ctx context.Context, id string) error
}

// APIKeyAuthenticator verifies API keys against hashed values in the database.
type APIKeyAuthenticator struct {
	store KeyStore
}

// NewAPIKeyAuthenticator returns an authenticator backed by store.
func NewAPIKeyAuthenticator(store KeyStore) *APIKeyAuthenticator {
	return &APIKeyAuthenticator{store: store}
}

// dummyHash is compared against when the prefix is unknown so both paths do the same work.
var dummyHash = HashAPIKey("msk_000000000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")

// Authenticate validates key and returns the owning tenant.
func (a *APIKeyAuthenticator) Authenticate(ctx context.Context, key string) (Principal, error) {
	prefix, ok := ParseAPIKey(key)
	if !ok {
		return Principal{}, ErrUnauthorized
	}
	given := HashAPIKey(key)
	row, err := a.store.GetAPIKeyByPrefix(ctx, prefix)
	if err != nil {
		subtle.ConstantTimeCompare(given, dummyHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, ErrUnauthorized
		}
		return Principal{}, fmt.Errorf("lookup api key: %w", err)
	}
	if subtle.ConstantTimeCompare(given, row.KeyHash) != 1 {
		return Principal{}, ErrUnauthorized
	}
	if err := a.store.TouchAPIKey(ctx, row.ID); err != nil {
		return Principal{}, fmt.Errorf("touch api key: %w", err)
	}
	return Principal{TenantID: row.TenantID, APIKeyID: row.ID}, nil
}

type principalKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the authenticated principal, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
