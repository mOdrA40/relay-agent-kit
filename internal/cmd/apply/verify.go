//go:build internaldelivery

package main

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/config"
	"relay.local/relay/internal/registry"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/store/db"
	"relay.local/relay/internal/webhook"
)

// The recovery job has the worker's existing column grants. Never give the
// API role access to encrypted signing material or mutate a recovered route.
func verifySnapshot() error {
	reg, err := registry.Load()
	if err != nil {
		return err
	}
	dsn, master, err := config.Secrets(os.Getenv, "relay_worker", true)
	if err != nil {
		return err
	}
	vault, err := webhook.NewVault(master, os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		return err
	}
	keys, err := os.OpenRoot("/keys")
	if err != nil {
		return err
	}
	defer func() { _ = keys.Close() }()
	data, err := os.ReadFile("/registry/routes")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := store.Open(ctx, dsn, 5*time.Second, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	queries := db.New(pool)
	expected := make(map[string]string)
	for _, e := range reg.Entries() {
		u, err := url.Parse(e.URL)
		if err != nil {
			return err
		}
		expected[e.TenantID.String()+" "+u.Hostname()] = e.URL
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		var tid, id pgtype.UUID
		if len(fields) != 3 || tid.Scan(fields[0]) != nil || id.Scan(fields[2]) != nil || !tid.Valid || !id.Valid {
			return errors.New("invalid route")
		}
		key := tid.String() + " " + fields[1]
		raw, ok := expected[key]
		if !ok {
			return errors.New("unexpected route")
		}
		delete(expected, key)
		if err := checkSecret(keys, tid, id); err != nil {
			return err
		}
		wire, err := keys.ReadFile(filepath.Join(tid.String(), id.String(), "secret"))
		if err != nil {
			return err
		}
		row, err := queries.RecoverySigningMaterial(ctx, db.RecoverySigningMaterialParams{
			TenantID: tid, ID: id, Url: raw, MasterKeyID: vault.KeyID(),
		})
		if err != nil {
			return err
		}
		secret, err := vault.Open(tid, id, row.SigningKeyVersion, row.Nonce, row.EncryptedSecret)
		if err != nil || !hmac.Equal(wire, []byte("whsec_"+base64.StdEncoding.EncodeToString(secret))) {
			return errors.New("signing material mismatch")
		}
	}
	if len(expected) != 0 {
		return errors.New("missing routes")
	}
	return pool.Ping(ctx)
}
