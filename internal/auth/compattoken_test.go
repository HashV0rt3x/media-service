package auth

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewCompatToken(t *testing.T) {
	tok, hash, err := NewCompatToken()
	if err != nil {
		t.Fatal(err)
	}
	if !uuidV4.MatchString(tok) {
		t.Fatalf("token %q is not a lower-case v4 UUID", tok)
	}
	if !bytes.Equal(hash, HashAPIKey(tok)) || len(hash) != 32 {
		t.Fatal("hash is not SHA-256 of the token")
	}
	tok2, _, _ := NewCompatToken()
	if tok2 == tok {
		t.Fatal("tokens not random")
	}
}

func TestCanonicalCompatToken(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"e51e55a1-7615-493e-9055-10ac9cc44ccd", "e51e55a1-7615-493e-9055-10ac9cc44ccd", true},
		{"E51E55A1-7615-493E-9055-10AC9CC44CCD", "e51e55a1-7615-493e-9055-10ac9cc44ccd", true},
		{"e51e55a17615493e905510ac9cc44ccd", "", false},
		{"e51e55a1-7615-493e-9055-10ac9cc44cc", "", false},
		{"e51e55a1-7615-493e-9055-10ac9cc44ccdd", "", false},
		{"g51e55a1-7615-493e-9055-10ac9cc44ccd", "", false},
		{"e51e55a1_7615-493e-9055-10ac9cc44ccd", "", false},
		{"msk_0123456789ab_AAAA", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := CanonicalCompatToken(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("CanonicalCompatToken(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNormalizeCompatScopes(t *testing.T) {
	got, err := NormalizeCompatScopes([]string{"write", " read", "write"})
	if err != nil || strings.Join(got, ",") != "read,write" {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range [][]string{nil, {}, {"admin"}, {"read", "upload"}} {
		if _, err := NormalizeCompatScopes(bad); err == nil {
			t.Errorf("scopes %v accepted", bad)
		}
	}
}

type fakeCompatStore struct {
	rows    map[string]db.GetCompatTokenByHashRow // key: string(hash)
	touched []string
	err     error
}

func (f *fakeCompatStore) GetCompatTokenByHash(_ context.Context, h []byte) (db.GetCompatTokenByHashRow, error) {
	if f.err != nil {
		return db.GetCompatTokenByHashRow{}, f.err
	}
	r, ok := f.rows[string(h)]
	if !ok {
		return db.GetCompatTokenByHashRow{}, pgx.ErrNoRows
	}
	return r, nil
}

func (f *fakeCompatStore) TouchCompatToken(_ context.Context, id string) error {
	f.touched = append(f.touched, id)
	return nil
}

func TestCompatTokenAuthenticate(t *testing.T) {
	active, activeHash, _ := NewCompatToken()
	revoked, revokedHash, _ := NewCompatToken()
	unknown, _, _ := NewCompatToken()
	now := time.Now()
	store := &fakeCompatStore{rows: map[string]db.GetCompatTokenByHashRow{
		string(activeHash):  {ID: "tok-1", TenantID: "tenant-a", TokenHash: activeHash, Scopes: []string{"read"}},
		string(revokedHash): {ID: "tok-2", TenantID: "tenant-a", TokenHash: revokedHash, Scopes: AllCompatScopes, RevokedAt: &now},
	}}
	a := NewCompatTokenAuthenticator(store)
	ctx := context.Background()

	p, err := a.Authenticate(ctx, strings.ToUpper(active)) // case-insensitive, like any UUID
	if err != nil || p.TenantID != "tenant-a" || p.TokenID != "tok-1" || !p.Can(ScopeRead) || p.Can(ScopeWrite) {
		t.Fatalf("active token: %+v, %v", p, err)
	}
	if len(store.touched) != 1 {
		t.Fatalf("last_used_at not touched: %v", store.touched)
	}
	for name, tok := range map[string]string{"revoked": revoked, "unknown": unknown, "malformed": "not-a-uuid", "api key": "msk_0123456789ab_x"} {
		if _, err := a.Authenticate(ctx, tok); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s token: err = %v, want ErrUnauthorized", name, err)
		}
	}
	if len(store.touched) != 1 {
		t.Fatalf("rejected tokens must not touch last_used_at: %v", store.touched)
	}

	store.err = errors.New("db down")
	if _, err := a.Authenticate(ctx, active); err == nil || errors.Is(err, ErrUnauthorized) {
		t.Fatalf("database error must not look like a bad token: %v", err)
	}
}
