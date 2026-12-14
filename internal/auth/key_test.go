package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestKey(t *testing.T) {
	token, digest := NewKey()
	next, second := NewKey()
	secret, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(token, "rlk_"))
	want := sha256.Sum256([]byte(token))
	if err != nil || len(secret) != 32 || !strings.HasPrefix(token, "rlk_") || !bytes.Equal(want[:], digest) || token == next || bytes.Equal(digest, second) {
		t.Fatal("invalid API key or digest")
	}
	got, err := Bearer(http.Header{"Authorization": {"bEaReR " + token}})
	if err != nil || !bytes.Equal(digest, got) {
		t.Fatal("valid key rejected")
	}
}

func TestRejectMalformed(t *testing.T) {
	token, _ := NewKey()
	valid := "Bearer " + token
	for _, values := range [][]string{
		nil, {""}, {valid, valid}, {valid + ", " + valid}, {"Basic " + token}, {token}, {"Bearer  " + token}, {"Bearer\t" + token},
		{valid + "="}, {valid + " "}, {valid[:len(valid)-1]}, {"Bearer abc_" + token[4:]},
		{"Bearer rlk_" + strings.Repeat("A", 42) + "B"}, {"Bearer rlk_" + strings.Repeat("+", 43)},
		{"Bearer rlk_" + strings.Repeat("A", 42) + "\n"},
	} {
		digest, err := Bearer(http.Header{"Authorization": values})
		if !errors.Is(err, ErrInvalidKey) || digest != nil {
			t.Fatal("invalid credentials accepted or unsafe diagnostic")
		}
	}
}
