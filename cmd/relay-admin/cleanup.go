package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
)

type cleanupSettings struct {
	tenant    pgtype.UUID
	retention time.Duration
	batch     int32
	apply     bool
}

func parseCleanup(args []string) (cleanupSettings, error) {
	flags := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tenant := flags.String("tenant", "", "tenant UUID")
	retention := flags.Duration("retention", store.MinCleanupRetention, "minimum retention")
	batch := flags.Int("batch", store.MaxCleanupBatch, "maximum events and admission buckets per batch")
	apply := flags.Bool("apply", false, "apply deletion")
	_ = flags.Bool("dry-run", false, "preview eligible rows")
	var cfg cleanupSettings
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return cfg, errors.New("invalid cleanup options")
	}
	var applySet, dryRunSet bool
	flags.Visit(func(f *flag.Flag) {
		applySet = applySet || f.Name == "apply"
		dryRunSet = dryRunSet || f.Name == "dry-run"
	})
	if applySet && dryRunSet {
		return cfg, errors.New("choose one cleanup mode")
	}
	if cfg.tenant.Scan(*tenant) != nil || !cfg.tenant.Valid || cfg.tenant.String() != *tenant ||
		*retention < store.MinCleanupRetention || *batch < 1 || *batch > store.MaxCleanupBatch {
		return cfg, errors.New("invalid cleanup bounds or tenant")
	}
	cfg.retention = *retention
	cfg.batch = int32(*batch)
	cfg.apply = *apply
	return cfg, nil
}

func runCleanup(ctx context.Context, args []string, dsn string, out io.Writer, log *slog.Logger) int {
	cfg, err := parseCleanup(args)
	if err != nil {
		log.Error("invalid cleanup options", "usage", "cleanup --tenant UUID [--dry-run|--apply] [--retention 168h] [--batch 100]")
		return 2
	}
	pool, err := store.Open(ctx, dsn, 5*time.Second, 2)
	if err != nil {
		log.Error("cleanup database unavailable")
		return 1
	}
	defer pool.Close()
	result, err := store.New(pool).Cleanup(ctx, cfg.tenant, cfg.retention, cfg.batch, cfg.apply)
	if err != nil {
		log.Error("cleanup operation failed")
		return 1
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		log.Error("cleanup result output failed")
		return 1
	}
	return 0
}
