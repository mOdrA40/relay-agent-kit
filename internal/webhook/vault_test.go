package webhook

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestVaultConfig(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range [][2]string{{"", "id"}, {"!", "id"}, {key + "\n", "id"}, {base64.StdEncoding.EncodeToString(make([]byte, 31)), "id"}, {key, ""}, {key, "bad id"}, {key, strings.Repeat("a", 129)}} {
		if _, err := NewVault(tc[0], tc[1]); err == nil || strings.Contains(err.Error(), key) {
			t.Fatal("bad configuration accepted or disclosed")
		}
	}
}

func TestVault(t *testing.T) {
	newVault := func(seed byte, id string) *Vault {
		t.Helper()
		v, err := NewVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32)), id)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := newVault(1, "master-1")
	tenant := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	endpoint := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	wire, n, c := v.Generate(tenant, endpoint, 1)
	other, n2, c2 := v.Generate(tenant, endpoint, 1)
	want, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(wire, "whsec_"))
	if err != nil || !strings.HasPrefix(wire, "whsec_") || len(want) != 32 || len(n) != 12 || len(c) != 48 || bytes.Contains(c, want) || v.KeyID() != "master-1" {
		t.Fatal("invalid secret representation")
	}
	if wire == other || bytes.Equal(n, n2) || bytes.Equal(c, c2) {
		t.Fatal("reused secret, nonce or ciphertext")
	}
	replica := newVault(1, "master-1")
	got, err := replica.Open(tenant, endpoint, 1, n, c)
	if err != nil || !bytes.Equal(got, want) || replica.CursorKey() != v.CursorKey() || v.CursorKey() == newVault(2, "master-1").CursorKey() {
		t.Fatal("replica key mismatch")
	}
	tamper := func(data []byte) []byte { out := bytes.Clone(data); out[0] ^= 1; return out }
	for _, tc := range []struct {
		vault            *Vault
		tenant, endpoint pgtype.UUID
		version          int32
		nonce, encrypted []byte
	}{
		{v, endpoint, endpoint, 1, n, c},
		{v, tenant, tenant, 1, n, c},
		{v, tenant, endpoint, 2, n, c},
		{v, tenant, endpoint, 1, tamper(n), c},
		{v, tenant, endpoint, 1, n, tamper(c)},
		{v, tenant, endpoint, 1, n[:11], c},
		{v, tenant, endpoint, 1, n, c[:47]},
		{newVault(1, "master-2"), tenant, endpoint, 1, n, c},
		{newVault(2, "master-1"), tenant, endpoint, 1, n, c},
	} {
		raw, err := tc.vault.Open(tc.tenant, tc.endpoint, tc.version, tc.nonce, tc.encrypted)
		if err == nil || raw != nil {
			t.Fatal("tampered secret accepted")
		}
	}
}
