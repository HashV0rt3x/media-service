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
