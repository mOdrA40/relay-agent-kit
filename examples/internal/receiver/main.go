// Command receiver is a deliberately small, isolated order-service demo.
// Inbox and ledger entries commit atomically in a dedicated database.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
	cert, err := tls.LoadX509KeyPair("/tls/server.crt", "/tls/server.key")
	if err != nil {
		logger.Error("tls_unavailable")
		os.Exit(1)
	}
	pool, err := openInbox()
	if err != nil {
		logger.Error("inbox_unavailable")
		os.Exit(1)
	}
	defer pool.Close()
	srv := http.Server{
		Handler:           newReceiver("/run/receiver/secret", logger, time.Now, (&inbox{db: pool}).apply),
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", ":443")
	cancel()
	if err != nil {
		logger.Error("listen_failed")
		os.Exit(1)
	}
	logger.Info("ready")
	if err := srv.ServeTLS(ln, "", ""); err != nil {
		logger.Error("stopped")
		os.Exit(1)
	}
}

type receiver struct {
	path  string
	log   *slog.Logger
	now   func() time.Time
	apply func(context.Context, string, string) (string, error)
}

func newReceiver(path string, logger *slog.Logger, now func() time.Time, apply func(context.Context, string, string) (string, error)) *receiver {
	return &receiver{path: path, log: logger, now: now, apply: apply}
}

var uuid = regexp.MustCompile("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")

func verified(headers http.Header, body, key []byte, now int64) bool {
	for _, name := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		if len(headers.Values(name)) != 1 {
			return false
		}
	}
	id, stamp := headers.Get("Webhook-Id"), headers.Get("Webhook-Timestamp")
	sec, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || sec < now-300 || sec > now+300 || stamp != strconv.FormatInt(sec, 10) || !uuid.MatchString(id) {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(headers.Get("Webhook-Signature")))
}

func readKey(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 53))
	if err != nil {
		return nil
	}
	wire := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if len(wire) != 50 || !strings.HasPrefix(wire, "whsec_") {
		return nil
	}
	key, err := base64.StdEncoding.Strict().DecodeString(wire[6:])
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}

func (s *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.RequestURI != "/hooks" {
		w.WriteHeader(404)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 300<<10))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	key := readKey(s.path)
	if key == nil {
		w.WriteHeader(503)
		return
	}
	defer clear(key)
	if !verified(r.Header, body, key, s.now().Unix()) {
		w.WriteHeader(401)
		return
	}
	var event struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(body, &event) != nil || event.Type == "" {
		w.WriteHeader(400)
		return
	}
	switch event.Type {
	case "payment.success", "payment.failed", "payment.slow":
	default:
		event.Type = "other"
	}
	s.log.Info("signed", "type", event.Type)
	if event.Type == "payment.failed" {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	result, err := s.apply(ctx, r.Header.Get("Webhook-Id"), event.Type)
	cancel()
	if err != nil {
		s.log.Warn("inbox_unavailable")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(503)
		return
	}
	s.log.Info(result, "type", event.Type)
	if result == "retry" {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(503)
		return
	}
	if event.Type == "payment.slow" && result == "applied" {
		// Simulate a lost response after the business effect has committed.
		select {
		case <-r.Context().Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
	w.WriteHeader(204)
}

const receiverDB = "postgres://consumer@inbox-db:5432/postgres?sslmode=disable"

func openInbox() (*pgxpool.Pool, error) {
	raw, err := os.ReadFile("/run/inbox-password")
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	cfg, err := pgxpool.ParseConfig(receiverDB)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.Password = strings.TrimSpace(string(raw))
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// The retry marker simulates a transient failure. It is never used as an
// acknowledgment. Only the inbox and ledger represent completed processing.
func (s *inbox) apply(ctx context.Context, id, kind string) (string, error) {
	if kind == "payment.success" {
		tag, err := s.db.Exec(ctx, "INSERT INTO retries(event_id) VALUES ($1) ON CONFLICT DO NOTHING", id)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() == 1 {
			return "retry", nil
		}
	}
	// A single implicit PostgreSQL transaction. Concurrent conflicts wait
	// for commit/rollback. Only a newly inserted ID produces a ledger row.
	tag, err := s.db.Exec(ctx, `
		WITH accepted AS (
			INSERT INTO inbox(event_id, kind) VALUES ($1, $2)
			ON CONFLICT (event_id) DO NOTHING RETURNING event_id, kind
		)
		INSERT INTO effects(event_id, kind) SELECT event_id, kind FROM accepted`, id, kind)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "duplicate", nil
	}
	return "applied", nil
}

type inbox struct {
	db *pgxpool.Pool
}
