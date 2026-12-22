// Command receiver is a deliberately small, isolated order-service demo.
// Its deduplication state is volatile. A real consumer must commit the ID and
// the business mutation atomically in durable storage before returning 2xx.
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
	"sync"
	"time"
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
	srv := http.Server{
		Handler:           newReceiver("/run/receiver/secret", logger, time.Now),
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
	path    string
	log     *slog.Logger
	now     func() time.Time
	mu      sync.Mutex
	applied map[string]bool
}

func newReceiver(path string, logger *slog.Logger, now func() time.Time) *receiver {
	return &receiver{path: path, log: logger, now: now, applied: make(map[string]bool)}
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
	result := s.apply(r.Header.Get("Webhook-Id"), event.Type)
	s.log.Info(result, "type", event.Type)
	if result == "retry" || result == "full" {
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

func (s *receiver) apply(id, kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	done, seen := s.applied[id]
	if done {
		return "duplicate"
	}
	if !seen {
		if len(s.applied) >= 100000 {
			return "full"
		}
		if kind == "payment.success" {
			s.applied[id] = false
			return "retry"
		}
	}
	s.applied[id] = true
	return "applied"
}
