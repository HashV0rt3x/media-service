package admin

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHashing(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=2,p=2$") {
		t.Fatalf("hash %q", h)
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("salt not random")
	}
	tests := []struct {
		pw, hash string
		ok       bool
		err      bool
	}{
		{"correct horse battery", h, true, false},
		{"correct horse batterz", h, false, false},
		{"", h, false, false},
		{"x", "$argon2i$v=19$m=65536,t=2,p=2$c2FsdA$aGFzaA", false, true},
		{"x", "plaintext", false, true},
		{"x", "$argon2id$v=19$m=999999999,t=2,p=2$c2FsdA$aGFzaA", false, true},
	}
	for i, tt := range tests {
		ok, err := VerifyPassword(tt.pw, tt.hash)
		if ok != tt.ok || (err != nil) != tt.err {
			t.Errorf("%d: ok=%v err=%v", i, ok, err)
		}
	}
	for pw, ok := range map[string]bool{"short": false, strings.Repeat("a", 12): true, strings.Repeat(" ", 20): false, strings.Repeat("ü", 12): true, strings.Repeat("a", 257): false} {
		if (CheckPolicy(pw) == nil) != ok {
			t.Errorf("policy(%q) want ok=%v", pw, ok)
		}
	}
}

func TestTOTP(t *testing.T) {
	// RFC 6238 appendix B (SHA-1 key "12345678901234567890"), last 6 of the 8-digit codes.
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	vectors := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range vectors {
		got, err := TOTPCode(secret, time.Unix(ts, 0))
		if err != nil || got != want {
			t.Errorf("TOTP(%d) = %s, want %s", ts, got, want)
		}
	}
	now := time.Unix(1111111111, 0)
	code, _ := TOTPCode(secret, now)
	prev, _ := TOTPCode(secret, now.Add(-30*time.Second))
	old, _ := TOTPCode(secret, now.Add(-90*time.Second))
	tests := []struct {
		name string
		code string
		ok   bool
	}{
		{"current", code, true},
		{"previous step (skew)", prev, true},
		{"too old", old, false},
		{"wrong", "000000", code == "000000"},
		{"short", code[:5], false},
		{"spaces trimmed", " " + code + " ", true},
	}
	for _, tt := range tests {
		if _, ok := VerifyTOTP(secret, tt.code, now); ok != tt.ok {
			t.Errorf("%s: ok=%v", tt.name, ok)
		}
	}
	step, _ := VerifyTOTP(secret, code, now)
	if step != 1111111111/30 {
		t.Fatalf("step %d", step)
	}
	s, _ := NewTOTPSecret()
	if len(s) != 32 {
		t.Fatalf("secret %q", s)
	}
	uri := ProvisioningURI("media-service", "a@b.uz", s)
	if !strings.HasPrefix(uri, "otpauth://totp/media-service:a@b.uz?") || !strings.Contains(uri, "secret="+s) {
		t.Fatalf("uri %s", uri)
	}
}
