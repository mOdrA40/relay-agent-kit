package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type command struct {
	action     string
	name       string
	tenant, id pgtype.UUID
}

func parse(args []string, terminal bool) (command, bool) {
	var c command
	if len(args) < 3 {
		return c, false
	}
	c.action = args[0] + " " + args[1]
	if c.action == "tenant create" {
		c.name = strings.TrimSpace(args[2])
		return c, len(args) == 3 && c.name != "" && utf8.ValidString(c.name)
	}
	if c.tenant.Scan(args[2]) != nil || c.tenant.String() != args[2] {
		return c, false
	}
	switch c.action {
	case "key create":
		return c, terminal && len(args) == 3
	case "key revoke", "endpoint rotate-secret":
		if len(args) != 4 || c.id.Scan(args[3]) != nil || c.id.String() != args[3] {
			return c, false
		}
		return c, c.action == "key revoke" || terminal
	}
	return c, false
}

// Secret-bearing commands require a terminal before opening a transaction.
// Only write to the terminal after the corresponding database commit.
func manage(ctx context.Context, c command, dsn string, out io.Writer) error {
	pool, err := store.Open(ctx, dsn, 5*time.Second, 2)
	if err != nil {
		return fmt.Errorf("open admin pool: %w", err)
	}
	defer pool.Close()
	s := store.New(pool)
	switch c.action {
	case "tenant create":
		id, err := s.CreateTenant(ctx, c.name)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, id.String())
		return err
	case "key create":
		token, digest := auth.NewKey()
		id, err := s.CreateKey(ctx, c.tenant, digest)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, id.String(), token)
		return err
	case "key revoke":
		return s.RevokeKey(ctx, c.tenant, c.id)
	case "endpoint rotate-secret":
		vault, err := webhook.NewVault(os.Getenv("RELAY_MASTER_KEY_B64"), os.Getenv("RELAY_MASTER_KEY_ID"))
		if err != nil {
			return err
		}
		var wire string
		err = s.RotateSecret(ctx, c.tenant, c.id, func(version int32) store.Secret {
			secret := store.Secret{Version: version, MasterKeyID: vault.KeyID()}
			wire, secret.Nonce, secret.Ciphertext = vault.Generate(c.tenant, c.id, version)
			return secret
		})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, wire)
		return err
	}
	return fmt.Errorf("unknown command")
}
