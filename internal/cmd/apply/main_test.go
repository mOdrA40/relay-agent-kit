//go:build internaldelivery

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/registry"
)

func TestLocalOnly(t *testing.T) {
	t.Setenv("RELAY_ENV", "production")
	if run(nil) == nil || run([]string{"validate"}) == nil || run([]string{"verify"}) == nil {
		t.Fatal("accepted production mode")
	}
}

func TestManagedKeys(t *testing.T) {
	keys, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = keys.Close() }()
	tenantA := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	tenantB := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	endpoint := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	wire := "whsec_" + strings.Repeat("A", 43) + "="
	if err := writeSecret(keys, tenantA, endpoint, wire); err != nil {
		t.Fatal(err)
	}
	if err := checkSecret(keys, tenantA, endpoint); err != nil {
		t.Fatal(err)
	}
	if checkSecret(keys, tenantB, endpoint) == nil || writeSecret(keys, tenantA, endpoint, "replacement") == nil {
		t.Fatal("foreign lookup or overwriting succeeded")
	}
	path := filepath.Join(tenantA.String(), endpoint.String(), "secret")
	data, err := keys.ReadFile(path)
	if err != nil || string(data) != wire {
		t.Fatal("wire key not preserved")
	}
	if runtime.GOOS != "windows" {
		info, err := keys.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("key must be private")
		}
	}
	const route = "https://demo.relay.internal/hook"
	desired, err := byTenant(keys, []registry.Entry{{TenantID: tenantB, URL: route, Events: []string{"b", "a"}}})
	if err != nil || len(desired) != 2 || len(desired[tenantA.String()].routes) != 0 ||
		desired[tenantB.String()].routes[route][0] != "a" {
		t.Fatal("missing old tenant or unsorted subscription")
	}
	if err := keys.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if checkSecret(keys, tenantA, endpoint) == nil {
		t.Fatal("empty key accepted")
	}
	if err := keys.Mkdir("invalid", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := byTenant(keys, nil); err == nil {
		t.Fatal("invalid tenant directory accepted")
	}
}
