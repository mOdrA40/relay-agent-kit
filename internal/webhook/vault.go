// Package webhook validates destinations and protects endpoint signing secrets.
package webhook

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5/pgtype"
)

type Vault struct {
	aead      cipher.AEAD
	keyID     string
	cursorKey [32]byte
}

var keyIDPattern = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")

func NewVault(masterB64, keyID string) (*Vault, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(masterB64)
	if err != nil || len(key) != 32 || base64.StdEncoding.EncodeToString(key) != masterB64 || !keyIDPattern.MatchString(keyID) {
		return nil, errors.New("invalid master key configuration")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("relay/endpoints/cursor/v1"))
	return &Vault{aead: aead, keyID: keyID, cursorKey: [32]byte(mac.Sum(nil))}, nil
}

func (v *Vault) KeyID() string       { return v.keyID }
func (v *Vault) CursorKey() [32]byte { return v.cursorKey }

// Fixed-width UUIDs and signing version precede the variable-length master key ID.
func (v *Vault) aad(tenant, endpoint pgtype.UUID, version int32) []byte {
	data := append([]byte("relay/signing-secret/v1/"), tenant.Bytes[:]...)
	data = append(data, endpoint.Bytes[:]...)
	data = binary.BigEndian.AppendUint32(data, uint32(version))
	return append(data, v.keyID...)
}

// Generate returns the wire secret once. Persist only nonce, ciphertext and key metadata.
func (v *Vault) Generate(tenant, endpoint pgtype.UUID, version int32) (wire string, nonce, ciphertext []byte) {
	var secret [32]byte
	rand.Read(secret[:])
	nonce = make([]byte, v.aead.NonceSize())
	rand.Read(nonce)
	ciphertext = v.aead.Seal(nil, nonce, secret[:], v.aad(tenant, endpoint, version))
	return "whsec_" + base64.StdEncoding.EncodeToString(secret[:]), nonce, ciphertext
}

func (v *Vault) Open(tenant, endpoint pgtype.UUID, version int32, nonce, ciphertext []byte) ([]byte, error) {
	if !tenant.Valid || !endpoint.Valid || version < 1 || len(nonce) != v.aead.NonceSize() || len(ciphertext) != 32+v.aead.Overhead() {
		return nil, errors.New("invalid signing secret metadata")
	}
	return v.aead.Open(nil, nonce, ciphertext, v.aad(tenant, endpoint, version))
}
