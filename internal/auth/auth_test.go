package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
)

func TestNewAPIKeyRoundTrip(t *testing.T) {
	key, prefix, hash, err := NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, "msk_"+prefix+"_") || len(hash) != 32 {
		t.Fatalf("bad key %q prefix %q", key, prefix)
	}
	if strings.Contains(string(hash), key) {
		t.Fatal("hash contains key")
	}
	got, ok := ParseAPIKey(key)
	if !ok || got != prefix {
		t.Fatalf("ParseAPIKey = %q, %v", got, ok)
	}
	k2, p2, _, _ := NewAPIKey()
	if k2 == key || p2 == prefix {
		t.Fatal("keys not random")
	}
}

func TestParseAPIKey(t *testing.T) {
	valid, _, _, _ := NewAPIKey()
	tests := []struct {
		name string
		key  string
		ok   bool
	}{
		{"valid", valid, true},
		{"empty", "", false},
		{"no scheme", strings.TrimPrefix(valid, "msk_"), false},
		{"wrong scheme", "xsk_" + valid[4:], false},
		{"truncated", valid[:len(valid)-1], false},
		{"extra", valid + "A", false},
		{"upper prefix", "msk_" + strings.ToUpper(valid[4:16]) + valid[16:], false},
		{"non-hex prefix", "msk_zzzzzzzzzzzz" + valid[16:], false},
		{"bad secret chars", valid[:len(valid)-1] + "!", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := ParseAPIKey(tt.key); ok != tt.ok {
				t.Fatalf("ParseAPIKey(%q) ok=%v, want %v", tt.key, ok, tt.ok)
			}
		})
	}
}

type fakeStore struct {
	rows    map[string]db.ApiKey
	err     error
	touched int
}

func (f *fakeStore) GetAPIKeyByPrefix(_ context.Context, prefix string) (db.ApiKey, error) {
	if f.err != nil {
		return db.ApiKey{}, f.err
	}
	r, ok := f.rows[prefix]
	if !ok {
		return db.ApiKey{}, pgx.ErrNoRows
	}
	return r, nil
}

func (f *fakeStore) TouchAPIKey(context.Context, string) error { f.touched++; return nil }

func TestAPIKeyAuthenticator(t *testing.T) {
	key, prefix, hash, _ := NewAPIKey()
	other, _, _, _ := NewAPIKey()
	store := &fakeStore{rows: map[string]db.ApiKey{prefix: {ID: "k1", TenantID: "t1", Prefix: prefix, KeyHash: hash}}}
	a := NewAPIKeyAuthenticator(store)

	tests := []struct {
		name    string
		key     string
		wantErr error
	}{
		{"valid", key, nil},
		{"unknown prefix", other, ErrUnauthorized},
		{"right prefix wrong secret", "msk_" + prefix + "_" + other[len(other)-43:], ErrUnauthorized},
		{"malformed", "Bearer junk", ErrUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := a.Authenticate(context.Background(), tt.key)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && (p.TenantID != "t1" || p.APIKeyID != "k1") {
				t.Fatalf("principal %+v", p)
			}
		})
	}
	store.err = errors.New("db down")
	if _, err := a.Authenticate(context.Background(), key); err == nil || errors.Is(err, ErrUnauthorized) {
		t.Fatalf("db errors must not look like auth failures: %v", err)
	}
}

func TestSigner(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := NewSigner(strings.Repeat("k", 32))
	s.now = func() time.Time { return now }
	claims := Claims{VideoID: "v1", TenantID: "t1", ViewerID: "student-7"}
	tok, signed, err := s.Sign(KindEmbed, claims, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if signed.Expires != now.Add(time.Hour).Unix() {
		t.Fatalf("expires %d", signed.Expires)
	}
	other := NewSigner(strings.Repeat("x", 32))
	other.now = s.now

	parts := strings.Split(tok, ".")
	tamperedPayload := parts[0] + "." + parts[1][:len(parts[1])-2] + "AA." + parts[2]
	tests := []struct {
		name   string
		signer *Signer
		kind   string
		tok    string
		at     time.Time
		ok     bool
	}{
		{"valid", s, KindEmbed, tok, now, true},
		{"expired", s, KindEmbed, tok, now.Add(time.Hour), false},
		{"wrong kind", s, KindUpload, tok, now, false},
		{"kind swapped in token", s, KindUpload, "mut." + parts[1] + "." + parts[2], now, false},
		{"tampered payload", s, KindEmbed, tamperedPayload, now, false},
		{"tampered sig", s, KindEmbed, parts[0] + "." + parts[1] + ".AAAA", now, false},
		{"other key", other, KindEmbed, tok, now, false},
		{"garbage", s, KindEmbed, "met.a.b.c", now, false},
		{"too long", s, KindEmbed, strings.Repeat("a", 3000), now, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := tt.at
			tt.signer.now = func() time.Time { return at }
			c, err := tt.signer.Verify(tt.kind, tt.tok)
			if tt.ok {
				if err != nil || c.VideoID != "v1" || c.ViewerID != "student-7" {
					t.Fatalf("verify: %v %+v", err, c)
				}
			} else if !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("want ErrInvalidToken, got %v", err)
			}
		})
	}
	if _, _, err := s.Sign(KindUpload, claims, 0); err == nil {
		t.Fatal("zero ttl accepted")
	}
}
