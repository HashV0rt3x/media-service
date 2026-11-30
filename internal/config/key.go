package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// decodeKey decodes a 32-byte key given as 64 hex characters or base64 (std or URL alphabet).
func decodeKey(s string) ([]byte, error) {
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				return nil, errors.New("must decode to exactly 32 bytes")
			}
			return b, nil
		}
	}
	return nil, errors.New("must be 32 bytes encoded as hex or base64")
}
