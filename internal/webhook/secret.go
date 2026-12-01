// Package webhook delivers HMAC-SHA256 signed lifecycle events to tenant endpoints with
// retries, delivery history and SSRF protection.
package webhook

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Sealer encrypts endpoint secrets at rest with AES-256-GCM.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer returns a Sealer for a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("webhook key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("gcm: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

// Seal encrypts plaintext; aad binds the ciphertext to its owner (tenant id).
func (s *Sealer) Seal(plaintext, aad string) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	return s.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad)), nil
}

// Open decrypts a value produced by Seal with the same aad.
func (s *Sealer) Open(sealed []byte, aad string) (string, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("sealed value too short")
	}
	pt, err := s.aead.Open(nil, sealed[:n], sealed[n:], []byte(aad))
	if err != nil {
		return "", errors.New("cannot decrypt webhook secret (wrong key or tampered)")
	}
	return string(pt), nil
}

// NewSecret returns a new endpoint signing secret ("whsec_" + 32 random bytes).
func NewSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random secret: %w", err)
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// Header names.
const (
	HeaderSignature = "X-Signature"
	HeaderTimestamp = "X-Webhook-Timestamp"
	HeaderEventID   = "X-Webhook-ID"
	HeaderEvent     = "X-Webhook-Event"
	HeaderDelivery  = "X-Webhook-Delivery"
)

// Sign returns the X-Signature value: "sha256=" + hex(HMAC-SHA256(secret, "<ts>.<body>")).
func Sign(secret string, ts int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte{'.'})
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// ErrBadSignature is returned by Verify.
var ErrBadSignature = errors.New("invalid webhook signature")

// Verify checks a received webhook (reference implementation for receivers). It rejects
// timestamps further than tolerance from now (replay protection).
func Verify(secret, signature, timestamp string, body []byte, now time.Time, tolerance time.Duration) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrBadSignature)
	}
	want := Sign(secret, ts, body)
	if !strings.HasPrefix(signature, "sha256=") || !hmac.Equal([]byte(signature), []byte(want)) {
		return ErrBadSignature
	}
	return nil
}

// basicAuthAAD binds a sealed Basic-auth password to its tenant and purpose, so it can never be
// swapped with a signing secret (sealed with the bare tenant id) or another tenant's value.
func basicAuthAAD(tenantID string) string { return "webhook-basic-auth:" + tenantID }

// SealBasicPassword encrypts the HTTP Basic password of a Kinescope-format webhook (Phase 14).
// We must send it on every delivery, so it is encrypted (not hashed) and never stored in clear.
func (s *Sealer) SealBasicPassword(password, tenantID string) ([]byte, error) {
	return s.Seal(password, basicAuthAAD(tenantID))
}

// OpenBasicPassword decrypts a value sealed by SealBasicPassword.
func (s *Sealer) OpenBasicPassword(sealed []byte, tenantID string) (string, error) {
	return s.Open(sealed, basicAuthAAD(tenantID))
}
