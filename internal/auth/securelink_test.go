package auth

import (
	"crypto/md5"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestSecureLink(t *testing.T) {
	s := NewSecureLinker("s3cr3t-s3cr3t-s3cr3t-s3cr3t-s3cr3t")
	exp := time.Unix(1_900_000_000, 0)
	vid := "0b6f2b5e-3c1e-4b8e-9a51-7a8f0b2f6a10"

	// Independent computation of what nginx does: md5("$expires:$vid:$secret"), base64url, no padding.
	sum := md5.Sum([]byte("1900000000:" + vid + ":s3cr3t-s3cr3t-s3cr3t-s3cr3t-s3cr3t"))
	want := strings.TrimRight(base64.URLEncoding.EncodeToString(sum[:]), "=")
	if got := s.Token(vid, exp); got != want || len(got) != 22 {
		t.Fatalf("token %q, want %q", got, want)
	}
	if got := s.Prefix(vid, exp); got != "/hls/"+want+"/1900000000/"+vid {
		t.Fatalf("prefix %q", got)
	}
	if s.Token(vid, exp.Add(time.Second)) == want || s.Token("0b6f2b5e-3c1e-4b8e-9a51-7a8f0b2f6a11", exp) == want {
		t.Fatal("token must change with expiry and video")
	}
	if NewSecureLinker("other-other-other-other-other-other").Token(vid, exp) == want {
		t.Fatal("token must depend on the secret")
	}
}

func TestSecureLinkModes(t *testing.T) {
	const secret = "s3cr3t-s3cr3t-s3cr3t-s3cr3t-s3cr3t"
	s := NewSecureLinker(secret)
	exp := time.Unix(1_900_000_000, 0)
	vid := "0b6f2b5e-3c1e-4b8e-9a51-7a8f0b2f6a10"
	nginx := func(msg string) string { // md5 of secure_link_md5's string, base64url, no padding
		sum := md5.Sum([]byte(msg))
		return strings.TrimRight(base64.URLEncoding.EncodeToString(sum[:]), "=")
	}
	tests := []struct {
		mode       LinkMode
		wantToken  string
		wantPrefix string
	}{
		{LinkOpen, nginx("1900000000:" + vid + ":" + secret), "/hls/%s/1900000000/" + vid},
		{LinkLocked, nginx("1900000000:" + vid + ":l:" + secret), "/hls/%s/1900000000/l/" + vid},
		{LinkApp, nginx("1900000000:" + vid + ":a:" + secret), "/hls/%s/1900000000/a/" + vid},
	}
	seen := map[string]LinkMode{}
	for _, tt := range tests {
		if !tt.mode.Valid() {
			t.Fatalf("mode %q not valid", tt.mode)
		}
		tok := s.TokenFor(vid, exp, tt.mode)
		if tok != tt.wantToken {
			t.Fatalf("mode %q: token %q, want %q", tt.mode, tok, tt.wantToken)
		}
		if got, want := s.PrefixFor(vid, exp, tt.mode), strings.Replace(tt.wantPrefix, "%s", tok, 1); got != want {
			t.Fatalf("mode %q: prefix %q, want %q", tt.mode, got, want)
		}
		if other, dup := seen[tok]; dup {
			t.Fatalf("modes %q and %q share a token", other, tt.mode)
		}
		seen[tok] = tt.mode
	}
	if s.Token(vid, exp) != s.TokenFor(vid, exp, LinkOpen) || s.Prefix(vid, exp) != s.PrefixFor(vid, exp, LinkOpen) {
		t.Fatal("Token/Prefix must be the open mode")
	}
	for _, bad := range []LinkMode{"x", "L", "la", "open"} {
		if bad.Valid() {
			t.Fatalf("mode %q must not be valid", bad)
		}
	}
}

func TestLinkModePolicy(t *testing.T) {
	tests := []struct {
		lock       bool
		page, app  LinkMode
		pageString string
	}{
		{false, LinkOpen, LinkOpen, "open"},
		{true, LinkLocked, LinkApp, "locked"},
	}
	for _, tt := range tests {
		if got := PageLinkMode(tt.lock); got != tt.page || got.String() != tt.pageString {
			t.Fatalf("lock %v: page mode %q (%s), want %q", tt.lock, got, got, tt.page)
		}
		if got := AppLinkMode(tt.lock); got != tt.app {
			t.Fatalf("lock %v: app mode %q, want %q", tt.lock, got, tt.app)
		}
		if PageLinkMode(tt.lock) == LinkApp {
			t.Fatal("pages must never get app links")
		}
	}
	if LinkApp.String() != "app" {
		t.Fatal(LinkApp.String())
	}
}
