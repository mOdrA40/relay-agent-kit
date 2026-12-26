//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/pressly/goose/v3"
	tc "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	tcn "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"relay.local/relay/db/migrations"
	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/httpapi"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			t.Fatalf("unexpected database error %s", pg.Code)
		}
		t.Fatalf("unexpected error %T", err)
	}
}

func randomBytes() []byte {
	var b [32]byte
	rand.Read(b[:])
	return b[:]
}

func testDB(t *testing.T, ctx context.Context) (*pgxpool.Pool, string, string, string) {
	t.Helper()
	db, admin, api, worker, _ := testBenchDB(t, ctx, false, "", false)
	return db, admin, api, worker
}

func testBenchDB(t *testing.T, ctx context.Context, diagnostics bool, dockerNetwork string, retainClaimLogs bool) (*pgxpool.Pool, string, string, string, tc.Container) {
	t.Helper()
	const image = "postgres:18.7-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35"
	command := []string{"postgres", "-c", "fsync=on", "-c", "synchronous_commit=on", "-c", "full_page_writes=on"}
	if diagnostics {
		command = append(command, "-c", "shared_preload_libraries=pg_stat_statements",
			"-c", "track_io_timing=on", "-c", "track_wal_io_timing=on")
		if benchNumber(t, "RELAY_BENCH_SUSTAINED_DB", 0, 0, 1) == 1 {
			buffers := benchNumber(t, "RELAY_BENCH_SHARED_BUFFERS_MB", 512, 128, 2048)
			walGB := benchNumber(t, "RELAY_BENCH_MAX_WAL_GB", 4, 1, 16)
			command = append(command, "-c", "shared_buffers="+strconv.Itoa(buffers)+"MB", "-c", "max_wal_size="+strconv.Itoa(walGB)+"GB",
				"-c", "checkpoint_timeout=10min", "-c", "wal_compression=lz4",
				"-c", "wal_init_zero=off", "-c", "wal_sync_method=fdatasync",
				"-c", "commit_delay=1000", "-c", "commit_siblings=1")
		}
	}
	password := hex.EncodeToString(randomBytes())
	options := []tc.ContainerCustomizer{postgres.WithDatabase("relay"), postgres.WithPassword(password), tc.WithCmd(command...),
		tc.WithHostConfigModifier(func(c *container.HostConfig) {
			c.PortBindings = network.PortMap{network.MustParsePort("5432/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
			if retainClaimLogs {
				c.LogConfig = container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "100m", "max-file": "3"}}
			}
		}),
	}
	const dbAlias = "relay-benchmark-db"
	if run := os.Getenv("RELAY_TEST_RUN_ID"); run != "" {
		options = append(options, tc.WithLabels(map[string]string{"relay.test.run": run}))
	}
	if dockerNetwork == "" {
		options = append(options, postgres.BasicWaitStrategies())
	} else {
		options = append(options, tcn.WithNetworkName([]string{dbAlias}, dockerNetwork),
			tc.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2)))
	}
	pg, err := postgres.Run(ctx, image, options...)
	tc.CleanupContainer(t, pg)
	requireOK(t, err)
	var dsn string
	if dockerNetwork == "" {
		dsn, err = pg.ConnectionString(ctx, "sslmode=disable")
		requireOK(t, err)
	} else {
		dsn = (&url.URL{Scheme: "postgres", User: url.UserPassword("postgres", password),
			Host: dbAlias + ":5432", Path: "/relay", RawQuery: "sslmode=disable"}).String()
	}
	pool, err := store.Open(ctx, dsn, 5*time.Second, 4)
	requireOK(t, err)
	t.Cleanup(pool.Close)
	roleURL := func(role string) string {
		pass := hex.EncodeToString(randomBytes())
		// Only fixed test role names and locally generated hex passwords reach this DDL.
		_, err := pool.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD '"+pass+"'")
		requireOK(t, err)
		u, err := url.Parse(dsn)
		requireOK(t, err)
		u.User = url.UserPassword(role, pass)
		return u.String()
	}
	admin, api, worker := roleURL("relay_admin"), roleURL("relay_api"), roleURL("relay_worker")
	db := stdlib.OpenDBFromPool(pool)
	defer func() { requireOK(t, db.Close()) }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files(), goose.WithLogger(goose.NopLogger()))
	requireOK(t, err)
	_, err = provider.UpTo(ctx, 1)
	requireOK(t, err)
	if store.New(pool).Ready(ctx) == nil {
		t.Fatal("old schema reported ready")
	}
	_, err = provider.UpTo(ctx, 2)
	requireOK(t, err)
	if store.New(pool).Ready(ctx) == nil {
		t.Fatal("M1 schema reported ready before ingestion migration")
	}
	_, err = provider.UpTo(ctx, 3)
	requireOK(t, err)
	if store.New(pool).Ready(ctx) == nil {
		t.Fatal("M4 schema reported ready before replay and admission migration")
	}
	var logs bytes.Buffer
	for i := 0; i < 2; i++ {
		if run(ctx, []string{"migrate", "--local-grants"}, dsn, "", slog.New(slog.NewTextHandler(&logs, nil))) != 0 {
			t.Fatal("migration failed")
		}
	}
	if strings.Contains(logs.String(), dsn) || !strings.Contains(logs.String(), "applied=1") || !strings.Contains(logs.String(), "applied=0") {
		t.Fatal("unexpected migration log")
	}
	return pool, admin, api, worker, pg
}

func TestTenantAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, admin, api, _ := testDB(t, ctx)
	master := base64.StdEncoding.EncodeToString(randomBytes())
	t.Setenv("RELAY_MASTER_KEY_B64", master)
	t.Setenv("RELAY_MASTER_KEY_ID", "test-1")
	vault, err := webhook.NewVault(master, "test-1")
	requireOK(t, err)
	p, err := store.Open(ctx, api, 5*time.Second, 10)
	requireOK(t, err)
	defer p.Close()
	s := store.New(p)
	requireOK(t, s.Ready(ctx))
	h := httpapi.New(s, vault, 5*time.Second)
	cli := func(ok bool, args ...string) string {
		t.Helper()
		c, valid := parse(args, true)
		if !valid {
			t.Fatal("CLI parse")
		}
		var out bytes.Buffer
		err := manage(ctx, c, admin, master, &out)
		if ok {
			requireOK(t, err)
		} else if err == nil || out.Len() != 0 {
			t.Fatal("foreign admin operation succeeded or leaked output")
		}
		return strings.TrimSpace(out.String())
	}
	a, b := cli(true, "tenant", "create", "A"), cli(true, "tenant", "create", "B")
	key := func(tenant string) (string, string) {
		fields := strings.Fields(cli(true, "key", "create", tenant))
		if len(fields) != 2 {
			t.Fatal("unexpected credential output")
		}
		return fields[0], fields[1]
	}
	kid, ka := key(a)
	_, kb := key(b)
	var digest []byte
	requireOK(t, db.QueryRow(ctx, "SELECT token_digest FROM api_keys WHERE tenant_id=$1 AND id=$2", a, kid).Scan(&digest))

	sum := sha256.Sum256([]byte(ka))
	if !bytes.Equal(digest, sum[:]) {
		t.Fatal("wrong key digest")
	}
	if _, err := p.Exec(ctx, "SELECT encrypted_secret FROM endpoints LIMIT 0"); err == nil {
		t.Fatal("API role can read secret")
	}
	const body = `{"url":"https://hooks.relay-demo.com/path?q=sensitive","event_types":["Order.created","order.created"]}`
	request := func(token, method, path string) *httptest.ResponseRecorder {
		payload := ""
		if method == "POST" {
			payload = body
		}
		r := httptest.NewRequestWithContext(ctx, method, "/v1/endpoints"+path, strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Tenant-ID", a)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(token, method, path string, status int) []byte {
		t.Helper()
		w := request(token, method, path)
		if w.Code != status {
			t.Fatalf("%s status %d want %d", method, w.Code, status)
		}
		if status != 201 && (strings.Contains(w.Body.String(), "whsec_") || strings.Contains(w.Body.String(), "signing_secret")) {
			t.Fatal("secret returned again")
		}
		if status >= 400 && (strings.Contains(w.Body.String(), "sensitive") || strings.Contains(w.Body.String(), token)) {
			t.Fatal("error leaked input")
		}
		return w.Body.Bytes()
	}
	unknown, _ := auth.NewKey()
	check(unknown, "GET", "", 401)
	var ep struct {
		ID     string
		Secret string `json:"signing_secret"`
	}
	requireOK(t, json.Unmarshal(check(ka, "POST", "", 201), &ep))
	var tenant, id pgtype.UUID
	requireOK(t, tenant.Scan(a))
	requireOK(t, id.Scan(ep.ID))
	if !strings.HasPrefix(ep.Secret, "whsec_") {
		t.Fatal("missing signing secret")
	}
	path := "/" + ep.ID
	check(kb, "GET", path, 404)
	check(kb, "DELETE", path, 404)
	if bytes.Contains(check(kb, "GET", "", 200), []byte(ep.ID)) {
		t.Fatal("foreign list item")
	}
	if !bytes.Contains(check(ka, "GET", path, 200), []byte(`"enabled":true`)) {
		t.Fatal("missing active endpoint")
	}
	verifySecret := func(wire string, version int32) {
		var sealed, nonce []byte
		requireOK(t, db.QueryRow(ctx, "SELECT encrypted_secret, nonce FROM endpoints WHERE tenant_id=$1 AND id=$2 AND signing_key_version=$3 AND master_key_id='test-1'", a, ep.ID, version).Scan(&sealed, &nonce))
		raw, err := vault.Open(tenant, id, version, nonce, sealed)
		requireOK(t, err)
		if wire != "whsec_"+base64.StdEncoding.EncodeToString(raw) || bytes.Contains(sealed, raw) {
			t.Fatal("invalid encrypted secret")
		}
	}
	verifySecret(ep.Secret, 1)
	// A failed second subscription must roll back both the first one and the endpoint.
	rollbackID := pgtype.UUID{Bytes: [16]byte(randomBytes()[:16]), Valid: true}
	_, nonce, sealed := vault.Generate(tenant, rollbackID, 1)
	_, err = s.CreateEndpoint(ctx, tenant, store.Endpoint{
		ID: rollbackID, URL: "https://hooks.relay-demo.com/", EventTypes: []string{"ok", "*"},
	}, store.Secret{MasterKeyID: vault.KeyID(), Version: 1, Nonce: nonce, Ciphertext: sealed})
	var constraint *pgconn.PgError
	if !errors.As(err, &constraint) || constraint.Code != "23514" {
		t.Fatal("expected subscription constraint violation")
	}
	if _, err := s.GetEndpoint(ctx, tenant, rollbackID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("partial endpoint committed")
	}
	cli(false, "endpoint", "rotate-secret", b, ep.ID)
	rotated := cli(true, "endpoint", "rotate-secret", a, ep.ID)
	if rotated == ep.Secret {
		t.Fatal("secret reused")
	}
	verifySecret(rotated, 2)
	var record string
	requireOK(t, db.QueryRow(ctx, `SELECT row_to_json(e)::text || row_to_json(k)::text
		FROM endpoints e JOIN api_keys k ON k.tenant_id=e.tenant_id
		WHERE e.tenant_id=$1 AND e.id=$2 AND k.id=$3`, a, ep.ID, kid).Scan(&record))
	for _, secret := range []string{ka, ep.Secret, rotated, master} {
		if strings.Contains(record, secret) {
			t.Fatal("plaintext credential persisted")
		}
	}
	assertSQL := func(code, query string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, query, args...)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("expected SQLSTATE %s", code)
		}
	}
	assertSQL("23503", "INSERT INTO endpoint_subscriptions VALUES ($1,$2,'foreign')", b, ep.ID)
	assertSQL("23514", "INSERT INTO endpoint_subscriptions VALUES ($1,$2,'*')", a, ep.ID)
	assertSQL("23514", "UPDATE endpoints SET url='https://other.com' WHERE tenant_id=$1 AND id=$2", a, ep.ID)
	assertSQL("23514", "INSERT INTO api_keys(tenant_id,token_digest) VALUES($1,'x')", a)
	assertSQL("23505", "INSERT INTO api_keys(tenant_id,token_digest) VALUES($1,$2)", b, digest)
	var count int
	requireOK(t, db.QueryRow(ctx, "SELECT count(*) FROM endpoint_subscriptions WHERE tenant_id=$1 AND endpoint_id=$2", a, ep.ID).Scan(&count))
	if count != 2 {
		t.Fatal("exact subscriptions lost")
	}
	check(ka, "DELETE", path, 204)
	check(ka, "DELETE", path, 204)
	if !bytes.Contains(check(ka, "GET", path, 200), []byte(`"enabled":false`)) {
		t.Fatal("not soft disabled")
	}
	// Prepare 99 enabled rows, then make eight simultaneous requests for the final slot.
	_, err = db.Exec(ctx, `INSERT INTO endpoints(id,tenant_id,url,signing_key_version,master_key_id,encrypted_secret,nonce)
 SELECT gen_random_uuid(),$1,'https://hooks.relay-demo.com',1,'test-1',decode(repeat('00',48),'hex'),decode(repeat('00',12),'hex') FROM generate_series(1,99)`, a)
	requireOK(t, err)
	start := make(chan struct{})
	results := make(chan int, 8)
	for range 8 {
		go func() { <-start; results <- request(ka, "POST", "").Code }()
	}
	close(start)
	statuses := map[int]int{}
	for range 8 {
		statuses[<-results]++
	}
	if statuses[201] != 1 || statuses[429] != 7 {
		t.Fatalf("cap results %v", statuses)
	}
	check(kb, "POST", "", 201)
	var page struct {
		Items []struct{ ID string }
		Next  string `json:"next_cursor"`
	}
	requireOK(t, json.Unmarshal(check(ka, "GET", "?limit=2", 200), &page))
	if len(page.Items) != 2 || page.Next == "" {
		t.Fatal("missing cursor")
	}
	next := "?cursor=" + url.QueryEscape(page.Next)
	check(kb, "GET", next, 400)
	more := check(ka, "GET", next, 200)
	for _, item := range page.Items {
		if bytes.Contains(more, []byte(item.ID)) {
			t.Fatal("duplicate on next page")
		}
	}
	cli(false, "key", "revoke", b, kid)
	check(ka, "GET", "", 200)
	cli(true, "key", "revoke", a, kid)
	check(ka, "GET", "", 401)
	check(kb, "GET", "", 200)
}
