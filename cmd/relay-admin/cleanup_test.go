package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestParseCleanupModes(t *testing.T) {
	const tenant = "a0000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		name      string
		options   []string
		apply     bool
		batch     int32
		retention time.Duration
	}{
		{"default dry run", nil, false, 100, 168 * time.Hour},
		{"explicit dry run", []string{"--dry-run", "--batch", "1"}, false, 1, 168 * time.Hour},
		{"explicit apply", []string{"--apply", "--retention", "240h"}, true, 100, 240 * time.Hour},
		{"explicit false", []string{"--apply=false"}, false, 100, 168 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parseCleanup(append([]string{"--tenant", tenant}, tc.options...))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.tenant.String() != tenant || cfg.apply != tc.apply || cfg.batch != tc.batch || cfg.retention != tc.retention {
				t.Fatalf("unexpected parsed configuration: %+v", cfg)
			}
		})
	}
}

func TestCleanupRejectsInvalidOptions(t *testing.T) {
	const tenant = "a0000000-0000-4000-8000-000000000001"
	for _, options := range [][]string{
		{"--apply", "--dry-run"}, {"--batch", "0"}, {"--batch", "101"}, {"--batch", "-1"},
		{"--retention", "167h59m"}, {"--retention", "invalid"}, {"--tenant", strings.ToUpper(tenant)},
		{"--tenant", "sensitive-marker"}, {"--unknown", "sensitive-marker"}, {"unexpected"},
	} {
		var logOutput, stdout bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logOutput, nil))
		args := append([]string{"--tenant", tenant}, options...)
		code := runCleanup(t.Context(), args, "sensitive-marker", &stdout, log)
		if code != 2 || stdout.Len() != 0 || strings.Contains(logOutput.String(), "sensitive-marker") {
			t.Fatalf("invalid options or private input mishandled, exit %d", code)
		}
	}
	if _, err := parseCleanup(nil); err == nil {
		t.Fatal("missing tenant must fail closed")
	}
}
