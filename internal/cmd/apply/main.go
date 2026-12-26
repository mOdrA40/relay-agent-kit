//go:build internaldelivery

// Command apply reconciles the dedicated local database with the operator registry.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/config"
	"relay.local/relay/internal/registry"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/store/db"
	"relay.local/relay/internal/webhook"
)

func main() {
	if run(os.Args[1:]) != nil {
		// Neither SQL errors nor file paths belong in the command output.
		fmt.Fprintln(os.Stderr, "internal registry operation failed")
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "verify" {
		return verifySnapshot()
	}
	if os.Getenv("RELAY_ENV") != "local" || len(args) > 1 || (len(args) == 1 && args[0] != "validate") {
		return errors.New("expected local registry operation")
	}
	reg, err := registry.Load()
	if err != nil || len(args) == 1 {
		return err
	}
	dsn, master, err := config.Secrets(os.Getenv, "relay_api", true)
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
	desired, err := byTenant(keys, reg.Entries())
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
	var lines []string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		ids := slices.Sorted(maps.Keys(desired))
		for _, id := range ids {
			if _, err := q.LockTenant(ctx, desired[id].id); err != nil {
				return err
			}
		}
		for _, id := range ids {
			rows, err := reconcile(ctx, q, vault, keys, desired[id])
			if err != nil {
				return err
			}
			lines = append(lines, rows...)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, line := range lines {
		if _, err := fmt.Println(line); err != nil {
			return err
		}
	}
	return nil
}

type tenant struct {
	id     pgtype.UUID
	routes map[string][]string
}

// Include previously managed tenants even after their last route is removed.
func byTenant(keys *os.Root, entries []registry.Entry) (map[string]*tenant, error) {
	dirs, err := fs.ReadDir(keys.FS(), ".")
	if err != nil {
		return nil, err
	}
	out := make(map[string]*tenant)
	for _, dir := range dirs {
		var id pgtype.UUID
		if !dir.IsDir() || id.Scan(dir.Name()) != nil || !id.Valid || id.String() != dir.Name() {
			return nil, errors.New("invalid tenant directory")
		}
		out[dir.Name()] = &tenant{id: id, routes: make(map[string][]string)}
	}
	for _, entry := range entries {
		name := entry.TenantID.String()
		if out[name] == nil {
			out[name] = &tenant{id: entry.TenantID, routes: make(map[string][]string)}
		}
		slices.Sort(entry.Events)
		out[name].routes[entry.URL] = entry.Events
	}
	return out, nil
}

func reconcile(ctx context.Context, q *db.Queries, vault *webhook.Vault, keys *os.Root, t *tenant) ([]string, error) {
	page := db.ListEndpointsParams{TenantID: t.id, PageSize: 100}
	active := make(map[string]pgtype.UUID)
	for {
		rows, err := q.ListEndpoints(ctx, page)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if webhook.ValidateInternalURL(row.Url) != nil {
				return nil, errors.New("external endpoint in local registry database")
			}
			if !row.Enabled {
				continue
			}
			slices.Sort(row.EventTypes)
			events, wanted := t.routes[row.Url]
			if wanted && slices.Equal(row.EventTypes, events) && !active[row.Url].Valid {
				if err := checkSecret(keys, t.id, row.ID); err != nil {
					return nil, err
				}
				active[row.Url] = row.ID
				continue
			}
			if _, err := q.DisableEndpoint(ctx, db.DisableEndpointParams{TenantID: t.id, ID: row.ID}); err != nil {
				return nil, err
			}
		}
		if len(rows) < int(page.PageSize) {
			break
		}
		last := rows[len(rows)-1]
		page.BeforeTime, page.BeforeID = last.CreatedAt, last.ID
	}
	var lines []string
	for _, raw := range slices.Sorted(maps.Keys(t.routes)) {
		id := active[raw]
		if !id.Valid {
			var err error
			id, err = create(ctx, q, vault, keys, t.id, raw, t.routes[raw])
			if err != nil {
				return nil, err
			}
		}
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		lines = append(lines, fmt.Sprintf("%s %s %s", t.id.String(), u.Hostname(), id.String()))
	}
	return lines, nil
}

func create(ctx context.Context, q *db.Queries, vault *webhook.Vault, keys *os.Root, tid pgtype.UUID, raw string, events []string) (pgtype.UUID, error) {
	id := pgtype.UUID{Valid: true}
	rand.Read(id.Bytes[:])
	id.Bytes[6] = id.Bytes[6]&0x0f | 0x40
	id.Bytes[8] = id.Bytes[8]&0x3f | 0x80
	wire, nonce, ciphertext := vault.Generate(tid, id, 1)
	// A failed or ambiguous commit can leave an orphan. Never reuse or delete
	// a file on failure because the database may have committed already.
	if err := writeSecret(keys, tid, id, wire); err != nil {
		return id, err
	}
	_, err := q.CreateEndpoint(ctx, db.CreateEndpointParams{
		TenantID: tid, ID: id, Url: raw, SigningKeyVersion: 1, MasterKeyID: vault.KeyID(), Nonce: nonce, EncryptedSecret: ciphertext,
	})
	if err != nil {
		return id, err
	}
	return id, q.Subscribe(ctx, db.SubscribeParams{TenantID: tid, EndpointID: id, EventTypes: events})
}

func writeSecret(keys *os.Root, tid, id pgtype.UUID, wire string) error {
	if err := keys.MkdirAll(tid.String(), 0700); err != nil {
		return err
	}
	dir := filepath.Join(tid.String(), id.String())
	if err := keys.Mkdir(dir, 0700); err != nil {
		return err
	}
	f, err := keys.OpenFile(filepath.Join(dir, "secret"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(wire)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func checkSecret(keys *os.Root, tid, id pgtype.UUID) error {
	dir := filepath.Join(tid.String(), id.String())
	parent, err := keys.Lstat(dir)
	if err != nil || !parent.IsDir() {
		return errors.New("missing endpoint directory")
	}
	info, err := keys.Lstat(filepath.Join(dir, "secret"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != 50 {
		return errors.New("invalid endpoint key file")
	}
	return nil
}
