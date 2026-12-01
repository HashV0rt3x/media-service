package kinescopecompat

import (
	"context"
	"crypto/sha1" // #nosec G505 -- RFC 4122 name-based UUIDs (v5), an identifier, not security
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
)

// Identifiers (contract §5): a UUID with or without dashes, or a 22-character base58 string,
// which we read as another encoding of the same 128-bit UUID (inferred from error 400301 —
// verify with a real account). Imported videos may also have aliases (numeric short ids, or
// base58 ids that are not UUID encodings) in video_public_ids.

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

var base58Index = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(base58Alphabet); i++ {
		t[base58Alphabet[i]] = int8(i) // #nosec G115 -- i < 58
	}
	return t
}()

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

func formatUUID(b []byte) string {
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// errBadID is error 400301 (identifier not parseable); errBadBase58 is 400302.
func errBadID(name string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: codeBadID, Message: "invalid identifier",
		Invalid: []invalidParam{{Name: name, Reason: "uuid", Message: name + " must be a UUID or a base58 identifier"}}}
}

func errBadBase58(name string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: codeBadBase58, Message: "invalid base58 identifier",
		Invalid: []invalidParam{{Name: name, Reason: "base58", Message: name + " contains a character outside base58 (0, O, I, l)"}}}
}

// decodeBase58UUID decodes a 21–22 character base58 string into a dashed UUID.
func decodeBase58UUID(s string) (string, bool) {
	n := new(big.Int)
	b58 := big.NewInt(58)
	for i := 0; i < len(s); i++ {
		d := base58Index[s[i]]
		if d < 0 {
			return "", false
		}
		n.Mul(n, b58)
		n.Add(n, big.NewInt(int64(d)))
	}
	if n.BitLen() > 128 {
		return "", false
	}
	b := n.FillBytes(make([]byte, 16))
	return formatUUID(b), true
}

// parseID normalises an identifier of any accepted form to a dashed lower-case UUID.
func parseID(name, s string) (string, error) {
	switch {
	case len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' &&
		isHex(strings.ReplaceAll(s, "-", "")):
		return strings.ToLower(s), nil
	case len(s) == 32 && isHex(s):
		return formatUUID(mustHex(strings.ToLower(s))), nil
	case len(s) == 21 || len(s) == 22:
		if strings.ContainsAny(s, "0OIl") {
			return "", errBadBase58(name)
		}
		if id, ok := decodeBase58UUID(s); ok {
			return id, nil
		}
	}
	return "", errBadID(name)
}

func mustHex(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

// parseOptionalID is parseID for an optional field ("" and nil mean absent).
func parseOptionalID(name string, s *string) (*string, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := parseID(name, *s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// isNumericAlias reports whether s looks like a numeric short id (old play links).
func isNumericAlias(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// resolveVideo finds a tenant's live video by any public identifier: its own id (any form),
// or an imported alias. Another tenant's video is "not found".
func (a *api) resolveVideo(ctx context.Context, tenantID, raw string) (db.Video, error) {
	videoID, err := a.resolveVideoID(ctx, raw)
	if err != nil {
		return db.Video{}, err
	}
	v, err := a.q.GetTenantVideo(ctx, db.GetTenantVideoParams{ID: videoID, TenantID: tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Video{}, errNotFound()
	}
	return v, err
}

// resolveVideoID maps a public identifier to a video id without checking the tenant.
func (a *api) resolveVideoID(ctx context.Context, raw string) (string, error) {
	candidates := []string{}
	if isNumericAlias(raw) {
		candidates = append(candidates, raw)
	} else {
		id, err := parseID("video_id", raw)
		if err != nil {
			return "", err
		}
		candidates = append(candidates, id)
		if len(raw) == 21 || len(raw) == 22 {
			candidates = append(candidates, raw) // an imported base58 alias that is not a UUID encoding
		}
	}
	for _, c := range candidates {
		row, err := a.q.ResolveVideoPublicID(ctx, c)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return "", err
		}
		return row.VideoID, nil
	}
	return "", errNotFound()
}

// defaultProjectNS is the namespace of the virtual "Default" project ids (decision D1).
var defaultProjectNS = mustHex("6f0c3b2a9d4e4b1f8c7a5e3d2b1a0f9e")

// defaultProjectID is the id of a tenant's virtual default project: UUIDv5(ns, tenant id).
func defaultProjectID(tenantID string) string {
	h := sha1.New() // #nosec G401 -- RFC 4122 name-based UUID, not a security function
	h.Write(defaultProjectNS)
	h.Write([]byte(tenantID))
	b := h.Sum(nil)[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}
