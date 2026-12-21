package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testDSN = "postgres://relay_api:private-marker%40pass@db.example:5432/relay?sslmode=verify-full&sslrootcert=/run/secrets/db_ca"

func TestSecrets(t *testing.T) {
	write := func(data string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "private-marker")
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	dbFile, keyFile := write(testDSN+"\r\n"), write("private-marker\n")
	values := map[string]string{"DATABASE_URL": testDSN, "RELAY_MASTER_KEY_B64": "private-marker"}
	get := func(k string) string { return values[k] }
	check := func(wantKey, valid bool) {
		t.Helper()
		dsn, key, err := Secrets(get, "relay_api", wantKey)
		if valid {
			if err != nil || dsn != testDSN || wantKey && key != "private-marker" || !wantKey && key != "" {
				t.Fatal("unexpected credentials")
			}
		} else if err == nil || strings.Contains(err.Error(), "private-marker") || key != "" || dsn != "" {
			t.Fatal("invalid credential source accepted or disclosed")
		}
	}
	check(true, true)
	values["RELAY_ENV"] = "local"
	check(true, true)
	values["DATABASE_URL_FILE"] = dbFile
	check(true, false)
	delete(values, "DATABASE_URL")
	values["RELAY_MASTER_KEY_B64_FILE"] = keyFile
	check(true, false)
	delete(values, "RELAY_MASTER_KEY_B64")
	check(true, true)
	values["RELAY_ENV"] = "production"
	check(true, true)
	check(false, true)
	for name, bad := range map[string]string{
		"RELAY_ENV": "prod", "DATABASE_URL": testDSN, "RELAY_MASTER_KEY_B64": "private-marker",
		"PGSERVICE": "private-marker", "PGOPTIONS": "private-marker", "PGSSLMODE": "disable",
		"DATABASE_URL_FILE": write(strings.Replace(testDSN, "verify-full", "disable", 1)),
	} {
		original := values[name]
		values[name] = bad
		check(true, false)
		values[name] = original
	}
	for _, file := range []string{"", "relative", t.TempDir(), keyFile + "-absent", write(""), write("key\nextra"), write("key\n\r\n"), write("key\x00"), write(strings.Repeat("x", 8193))} {
		values["RELAY_MASTER_KEY_B64_FILE"] = file
		check(true, false)
	}
	delete(values, "RELAY_MASTER_KEY_B64_FILE")
	check(false, true)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dbFile, 0644); err != nil {
			t.Fatal(err)
		}
		check(false, false)
	}
}

func TestProductionDatabase(t *testing.T) {
	get := func(string) string { return "" }
	for _, host := range []string{"db.internal", "127.0.0.1", "[2001:db8::1]"} {
		if !productionDatabase(get, strings.Replace(testDSN, "db.example", host, 1), "relay_api") {
			t.Fatal("valid TCP URL rejected")
		}
	}
	for _, change := range [][2]string{
		{"postgres:", "mysql:"}, {"relay_api", "relay_worker"}, {":private-marker%40pass", ""},
		{"%40", "@"}, {"db.example", "db1,db2"}, {"db.example", "%2Ftmp"}, {"db.example", "db%2Cdb2"},
		{"db.example", "[fe80::1%25eth0]"}, {"db.example", ""}, {":5432", ":65536"}, {":5432", ":0"},
		{"/relay?", "/?"}, {"/relay?", "/one/two?"}, {"verify-full", "require"}, {"verify-full", "disable"},
		{"/run/secrets/db_ca", "relative"}, {"&sslrootcert=/run/secrets/db_ca", ""},
		{"db_ca", "db_ca&host=other"}, {"db_ca", "db_ca&sslmode=disable"}, {"db_ca", "db_ca&sslrootcert=/tmp/ca"},
		{"db_ca", "db_ca&service=other"}, {"db_ca", "db_ca#fragment"}, {"db_ca", "db_ca;sslmode=disable"},
	} {
		if productionDatabase(get, strings.Replace(testDSN, change[0], change[1], 1), "relay_api") {
			t.Errorf("invalid override accepted: %s", change[1])
		}
	}
}
