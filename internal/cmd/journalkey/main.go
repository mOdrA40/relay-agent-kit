// Command journalkey provisions the dedicated local publisher. It never
// exports credentials through stdout, logs, arguments or the receiver.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/config"
	"relay.local/relay/internal/store"
)

func main() {
	if err := provision(); err != nil {
		fmt.Fprintln(os.Stderr, "journal provisioning failed, inspect private installation before retrying")
		os.Exit(1)
	}
}

func provision() error {
	if os.Getenv("RELAY_ENV") != "local" {
		return errors.New("local installation required")
	}
	dsn, _, err := config.Secrets(os.Getenv, "relay_admin", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := store.Open(ctx, dsn, 5*time.Second, 1)
	if err != nil {
		return err
	}
	defer pool.Close()
	s := store.New(pool)
	// A partial installation is never overwritten or silently adopted.
	if err := os.Mkdir("/publisher/identity", 0700); err != nil {
		return err
	}
	tenant, err := s.CreateTenant(ctx, "Relay Git journal")
	if err != nil {
		return err
	}
	if err := os.WriteFile("/publisher/identity/tenant", []byte(tenant.String()+"\n"), 0600); err != nil {
		return err
	}
	token, digest := auth.NewKey()
	if err := os.WriteFile("/publisher/identity/header", []byte("Authorization: Bearer "+token+"\n"), 0600); err != nil {
		return err
	}
	id, err := s.CreateKey(ctx, tenant, digest)
	if err != nil {
		return err
	}
	return os.WriteFile("/publisher/identity/key-id", []byte(id.String()+"\n"), 0600)
}
