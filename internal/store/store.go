// Package store owns scoped database operations for Relay.
package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay.local/relay/internal/store/db"
)

var (
	ErrNotFound = errors.New("not found")
	ErrLimit    = errors.New("enabled endpoint limit reached")
)

type Store struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	timeout time.Duration
}

// New shares the pool's configured timeout across acquisition and execution.
func New(pool *pgxpool.Pool) *Store {
	timeout := pool.Config().ConnConfig.ConnectTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Store{pool: pool, queries: db.New(pool), timeout: timeout}
}

func poolConfig(dsn string, timeout time.Duration, maxConns int32) (*pgxpool.Config, error) {
	if timeout < time.Millisecond || timeout.Milliseconds() > math.MaxInt32 || maxConns < 1 {
		return nil, errors.New("invalid database timeout or pool size")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 || u.Fragment != "" {
		return nil, errors.New("invalid database URL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || cfg.ConnConfig.Database == "" || cfg.HealthCheckPeriod <= 0 ||
		cfg.MinConns < 0 || cfg.MinIdleConns < 0 || cfg.MinConns > maxConns || cfg.MinIdleConns > maxConns {
		// Parse errors can contain the entire connection string.
		return nil, errors.New("invalid database settings")
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.ConnectTimeout = timeout
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(timeout.Milliseconds(), 10)
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	return cfg, nil
}

func Open(ctx context.Context, dsn string, timeout time.Duration, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(dsn, timeout, maxConns)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("cannot initialize database pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("database unavailable")
	}
	return pool, nil
}

// Ready checks the Goose-owned metadata table, which is outside sqlc's schema.
func (s *Store) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	const query = `SELECT EXISTS (
		SELECT 1 FROM public.goose_db_version WHERE version_id = 4 AND is_applied
	)`
	var applied bool
	if err := s.pool.QueryRow(ctx, query).Scan(&applied); err != nil {
		return fmt.Errorf("check migration: %w", err)
	}
	if !applied {
		return errors.New("replay and admission migration missing")
	}
	return nil
}

func (s *Store) CreateTenant(ctx context.Context, name string) (pgtype.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	id, err := s.queries.CreateTenant(ctx, name)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("create tenant: %w", err)
	}
	return id, nil
}

func (s *Store) CreateKey(ctx context.Context, tenant pgtype.UUID, digest []byte) (pgtype.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	id, err := s.queries.CreateKey(ctx, db.CreateKeyParams{TenantID: tenant, TokenDigest: digest})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("create key: %w", err)
	}
	return id, nil
}

func (s *Store) RevokeKey(ctx context.Context, tenant, id pgtype.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.queries.RevokeKey(ctx, db.RevokeKeyParams{TenantID: tenant, ID: id})
	if err != nil {
		return fmt.Errorf("revoke key: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) Authenticate(ctx context.Context, digest []byte) (pgtype.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	tenant, err := s.queries.Authenticate(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrNotFound
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("authenticate key: %w", err)
	}
	return tenant, nil
}

// The lock and the count must be separate statements at READ COMMITTED.
// After waiting for the lock, the count sees the preceding writer's commit.
func (s *Store) withTenant(ctx context.Context, tenant pgtype.UUID, fn func(context.Context, *db.Queries) error) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockTenant(ctx, tenant); err != nil {
			return fmt.Errorf("lock tenant: %w", err)
		}
		return fn(ctx, q)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
