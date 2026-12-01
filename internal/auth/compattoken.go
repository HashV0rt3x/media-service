package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
)

// Compatibility API tokens (Kinescope-compatible API, docs/kinescope-compat/contract.md §2).
//
// The token is a random version-4 UUID — the format compatible clients expect — so it carries
// 122 random bits. Only SHA-256 of its canonical lower-case form is stored; lookup is by that
// hash (an attacker cannot steer the index comparison without knowing a preimage), and the
// stored hash is compared once more in constant time, like API keys. A token is shown once.

// Compat token scopes (contract §2).
const (
	ScopeRead   = "read"
	ScopeWrite  = "write"
	ScopeDelete = "delete"
)

// AllCompatScopes is the default scope set of a new token.
var AllCompatScopes = []string{ScopeRead, ScopeWrite, ScopeDelete}

// NewCompatToken returns a new token (plaintext, shown once) and its hash.
func NewCompatToken() (plaintext string, hash []byte, err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, fmt.Errorf("random token: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	plaintext = fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	return plaintext, HashAPIKey(plaintext), nil
}

// CanonicalCompatToken returns the lower-case dashed form of a UUID-format token, or false.
func CanonicalCompatToken(s string) (string, bool) {
	if len(s) != 36 {
		return "", false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", false
			}
		default:
			if !isHexDigit(c) {
				return "", false
			}
		}
	}
	return strings.ToLower(s), true
}

// NormalizeCompatScopes validates a scope list and returns it sorted and de-duplicated.
func NormalizeCompatScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, errors.New("at least one scope is required")
	}
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		s = strings.TrimSpace(s)
		if !slices.Contains(AllCompatScopes, s) {
			return nil, fmt.Errorf("unknown scope %q (allowed: read, write, delete)", s)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out, nil
}

// CompatPrincipal is a caller authenticated with a compat token.
type CompatPrincipal struct {
	TenantID string
	TokenID  string
	Scopes   []string
}

// Can reports whether the token has scope.
func (p CompatPrincipal) Can(scope string) bool { return slices.Contains(p.Scopes, scope) }

// CompatTokenStore is the subset of queries the compat authenticator needs.
type CompatTokenStore interface {
	GetCompatTokenByHash(ctx context.Context, tokenHash []byte) (db.GetCompatTokenByHashRow, error)
	TouchCompatToken(ctx context.Context, id string) error
}

// CompatTokenAuthenticator verifies compat tokens against hashed values in the database.
type CompatTokenAuthenticator struct {
	store CompatTokenStore
}

// NewCompatTokenAuthenticator returns an authenticator backed by store.
func NewCompatTokenAuthenticator(store CompatTokenStore) *CompatTokenAuthenticator {
	return &CompatTokenAuthenticator{store: store}
}

var dummyCompatHash = HashAPIKey("00000000-0000-4000-8000-000000000000")

// Authenticate validates token and returns its tenant and scopes. Malformed, unknown and revoked
// tokens all return ErrUnauthorized.
func (a *CompatTokenAuthenticator) Authenticate(ctx context.Context, token string) (CompatPrincipal, error) {
	canon, ok := CanonicalCompatToken(token)
	if !ok {
		return CompatPrincipal{}, ErrUnauthorized
	}
	given := HashAPIKey(canon)
	row, err := a.store.GetCompatTokenByHash(ctx, given)
	if err != nil {
		subtle.ConstantTimeCompare(given, dummyCompatHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return CompatPrincipal{}, ErrUnauthorized
		}
		return CompatPrincipal{}, fmt.Errorf("lookup compat token: %w", err)
	}
	if subtle.ConstantTimeCompare(given, row.TokenHash) != 1 || row.RevokedAt != nil {
		return CompatPrincipal{}, ErrUnauthorized
	}
	if err := a.store.TouchCompatToken(ctx, row.ID); err != nil {
		return CompatPrincipal{}, fmt.Errorf("touch compat token: %w", err)
	}
	return CompatPrincipal{TenantID: row.TenantID, TokenID: row.ID, Scopes: slices.Clone(row.Scopes)}, nil
}

func isHexDigit(c rune) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
