package webhook

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"id":"e1","type":"video.ready"}`)
	sig := Sign("whsec_abc", now.Unix(), body)
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != 7+64 {
		t.Fatalf("sig %q", sig)
	}
	ts := "1800000000"
	tests := []struct {
		name   string
		secret string
		sig    string
		ts     string
		body   []byte
		at     time.Time
		ok     bool
	}{
		{"valid", "whsec_abc", sig, ts, body, now, true},
		{"valid within tolerance", "whsec_abc", sig, ts, body, now.Add(4 * time.Minute), true},
		{"wrong secret", "whsec_xyz", sig, ts, body, now, false},
		{"body changed", "whsec_abc", sig, ts, append(body, ' '), now, false},
		{"timestamp changed", "whsec_abc", sig, "1800000001", body, now, false},
		{"replayed later", "whsec_abc", sig, ts, body, now.Add(10 * time.Minute), false},
		{"no prefix", "whsec_abc", strings.TrimPrefix(sig, "sha256="), ts, body, now, false},
		{"garbage ts", "whsec_abc", sig, "abc", body, now, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Verify(tt.secret, tt.sig, tt.ts, tt.body, tt.at, 5*time.Minute)
			if (err == nil) != tt.ok {
				t.Fatalf("Verify = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	base := 30 * time.Second
	tests := []struct {
		attempt int
		jitter  float64
		want    time.Duration
	}{
		{1, 0, 30 * time.Second},
		{2, 0, time.Minute},
		{5, 0, 8 * time.Minute},
		{11, 0, 6 * time.Hour}, // 30s*1024 = 8.5h -> capped
		{100, 0, 6 * time.Hour},
		{3, 0.2, 144 * time.Second},
		{3, -0.2, 96 * time.Second},
		{0, 0, 30 * time.Second},
	}
	for _, tt := range tests {
		if got := Backoff(base, tt.attempt, tt.jitter); got != tt.want {
			t.Errorf("Backoff(%d,%v) = %v, want %v", tt.attempt, tt.jitter, got, tt.want)
		}
	}
	// Total schedule for 15 attempts stays within ~2 days.
	var total time.Duration
	for a := 1; a < 15; a++ {
		total += Backoff(base, a, 0)
	}
	if total < 24*time.Hour || total > 48*time.Hour {
		t.Fatalf("total retry window %v", total)
	}
}

func TestValidateURL(t *testing.T) {
	tests := []struct {
		url          string
		allowPrivate bool
		ok           bool
	}{
		{"https://myrobo.uz/hooks/media", false, true},
		{"https://api.myrobo.uz:8443/x?y=1", false, true},
		{"http://myrobo.uz/hook", false, false},
		{"http://myrobo.uz/hook", true, true},
		{"https://127.0.0.1/hook", false, false},
		{"https://10.0.0.5/hook", false, false},
		{"https://169.254.169.254/latest/meta-data", false, false},
		{"https://[::1]/hook", false, false},
		{"https://localhost/hook", false, false},
		{"https://foo.localhost/hook", false, false},
		{"https://user:pw@myrobo.uz/hook", false, false},
		{"ftp://myrobo.uz/x", false, false},
		{"/relative", false, false},
		{"https://myrobo.uz/#frag", false, false},
		{"https://127.0.0.1/hook", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			_, err := ValidateURL(tt.url, tt.allowPrivate)
			if (err == nil) != tt.ok {
				t.Fatalf("ValidateURL(%q, %v) = %v, want ok=%v", tt.url, tt.allowPrivate, err, tt.ok)
			}
		})
	}
}

func TestPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2a00:1450:4001::1": true, "195.158.0.1": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false,
		"100.64.0.1": false, "169.254.169.254": false, "::1": false, "fd00::1": false,
		"fe80::1": false, "::ffff:127.0.0.1": false, "224.0.0.1": false, "0.0.0.0": false,
	} {
		if got := PublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("PublicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestClientBlocksPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	// srv listens on 127.0.0.1: blocked unless private targets are allowed.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, nil)
	if _, err := NewHTTPClient(time.Second, false).Do(req); err == nil || !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("want ErrBlockedAddress, got %v", err)
	}
	req, _ = http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, nil)
	resp, err := NewHTTPClient(time.Second, true).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Redirects are not followed.
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	}))
	defer redir.Close()
	req, _ = http.NewRequestWithContext(context.Background(), http.MethodPost, redir.URL, nil)
	resp, err = NewHTTPClient(time.Second, true).Do(req)
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect followed? %v %v", err, resp)
	}
	_ = resp.Body.Close()
}

func TestSealer(t *testing.T) {
	s, err := NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := NewSecret()
	sealed, err := s.Seal(sec, "tenant-1")
	if err != nil || bytes.Contains(sealed, []byte(sec)) {
		t.Fatalf("seal: %v", err)
	}
	if got, err := s.Open(sealed, "tenant-1"); err != nil || got != sec {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := s.Open(sealed, "tenant-2"); err == nil {
		t.Fatal("opened with another tenant's aad")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := s.Open(sealed, "tenant-1"); err == nil {
		t.Fatal("opened tampered ciphertext")
	}
	other, _ := NewSealer(bytes.Repeat([]byte{8}, 32))
	good, _ := s.Seal(sec, "t")
	if _, err := other.Open(good, "t"); err == nil {
		t.Fatal("opened with another key")
	}
	if _, err := NewSealer([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
	if !strings.HasPrefix(sec, "whsec_") || len(sec) != 6+43 {
		t.Fatalf("secret %q", sec)
	}
}

func TestSealBasicPassword(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	s, err := NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.SealBasicPassword("hunter2-secret", "tenant-a")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2-secret")) {
		t.Fatal("password visible in the sealed value")
	}
	if got, err := s.OpenBasicPassword(sealed, "tenant-a"); err != nil || got != "hunter2-secret" {
		t.Fatalf("round trip: %q %v", got, err)
	}
	if _, err := s.OpenBasicPassword(sealed, "tenant-b"); err == nil {
		t.Fatal("opened with another tenant")
	}
	if _, err := s.Open(sealed, "tenant-a"); err == nil {
		t.Fatal("a Basic-auth password must not open as a signing secret")
	}
}
