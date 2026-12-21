package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"relay.local/relay/db/migrations"
)

func TestBaselineEmbedded(t *testing.T) {
	sql, err := migrations.Files().ReadFile("00001_baseline.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(sql, []byte("-- +goose Up")) {
		t.Fatal("missing forward migration header")
	}
}

func TestRunRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		url  string
		want int
	}{
		{"no command", nil, "", 2},
		{"down", []string{"down"}, "", 2},
		{"extra argument", []string{"migrate", "sensitive"}, "", 2},
		{"missing URL", []string{"migrate"}, "", 2},
		{"no host", []string{"migrate"}, "postgres:///db", 2},
		{"no database", []string{"migrate"}, "postgres://127.0.0.1/", 2},
		{"bad SSL mode", []string{"migrate"}, "postgres://127.0.0.1/db?sslmode=sensitive", 2},
		{"invalid URL", []string{"migrate"}, "postgres://user:sensitive@127.0.0.1:bad/db", 2},
		{"cancelled", []string{"migrate"}, "postgresql://user:sensitive@127.0.0.1/db", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			got := run(ctx, tc.args, tc.url, "", slog.New(slog.NewTextHandler(&buf, nil)))
			if got != tc.want {
				t.Fatalf("exit code = %d, want %d", got, tc.want)
			}
			if buf.Len() == 0 || strings.Contains(buf.String(), "sensitive") {
				t.Fatal("missing diagnostic or exposed private input")
			}
		})
	}
}
