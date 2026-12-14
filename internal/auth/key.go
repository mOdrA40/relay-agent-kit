// Package auth handles API keys. Tenant identity comes from a live digest lookup.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
)

const prefix = "rlk_"

var ErrInvalidKey = errors.New("invalid credentials")

// NewKey returns a one-time token and the only value suitable for storage.
func NewKey() (token string, digest []byte) {
	var key [32]byte
	rand.Read(key[:])
	token = prefix + base64.RawURLEncoding.EncodeToString(key[:])
	sum := sha256.Sum256([]byte(token))
	return token, sum[:]
}

func Digest(token string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(token, prefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(32) {
		return nil, ErrInvalidKey
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidKey
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], nil
}

func Bearer(header http.Header) ([]byte, error) {
	values := header.Values("Authorization")
	if len(values) != 1 {
		return nil, ErrInvalidKey
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return nil, ErrInvalidKey
	}
	return Digest(token)
}
