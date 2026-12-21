//go:build integration && staging

package webhook_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

type stageReceipt struct {
	id        string
	body      []byte
	timestamp int64
	status    int
}

type stageReceiver struct {
	server   *httptest.Server
	mu       sync.Mutex
	keys     map[string][]byte
	history  map[string][]stageReceipt
	rejected int
}

func newStageReceiver(t *testing.T, cert tls.Certificate) *stageReceiver {
	t.Helper()
	r := &stageReceiver{keys: make(map[string][]byte), history: make(map[string][]stageReceipt)}
	r.server = httptest.NewUnstartedServer(r)
	r.server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	r.server.Config.ReadTimeout = 5 * time.Second
	r.server.Config.WriteTimeout = 5 * time.Second
	r.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	r.server.StartTLS()
	t.Cleanup(func() {
		r.server.Close()
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.rejected != 0 {
			t.Errorf("unexpected or unauthenticated receiver requests: %d", r.rejected)
		}
	})
	return r
}

func (r *stageReceiver) address() string { return r.server.Listener.Addr().String() }

func (r *stageReceiver) register(path, wireSecret string) {
	raw, ok := strings.CutPrefix(wireSecret, "whsec_")
	key, err := base64.StdEncoding.Strict().DecodeString(raw)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !ok || err != nil || len(key) != 32 {
		r.rejected++
		return
	}
	r.keys[path] = key
}

func (r *stageReceiver) receipts(path string) []stageReceipt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.history[path])
}

func (r *stageReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 512<<10))
	r.mu.Lock()
	defer r.mu.Unlock()
	const host = "hooks.relay-demo.com"
	path := req.URL.Path
	record, ok := verifyStageRequest(r.keys[path], req.Header, body, time.Now().Unix())
	if !ok || err != nil || req.Method != http.MethodPost || req.Host != host ||
		req.TLS == nil || req.TLS.ServerName != host || req.Header.Get("Content-Type") != "application/json" {
		r.rejected++
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	first := true
	for _, prev := range r.history[path] {
		if prev.id == record.id {
			if !bytes.Equal(prev.body, body) {
				r.rejected++
				w.WriteHeader(http.StatusConflict)
				return
			}
			first = false
		}
	}
	record.status = http.StatusNoContent
	switch path {
	case "/success":
	case "/retry":
		if first {
			w.Header().Set("Retry-After", "1")
			record.status = http.StatusServiceUnavailable
		}
	case "/redirect":
		w.Header().Set("Location", "https://hooks.relay-demo.com/trap")
		record.status = http.StatusFound
	default:
		r.rejected++
		w.WriteHeader(http.StatusNotFound)
		return
	}
	r.history[path] = append(r.history[path], record)
	w.WriteHeader(record.status)
}

// Verify the wire representation independently of Relay's sender.
func verifyStageRequest(key []byte, h http.Header, body []byte, now int64) (stageReceipt, bool) {
	for _, name := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		if len(h.Values(name)) != 1 {
			return stageReceipt{}, false
		}
	}
	id, raw := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp")
	var event pgtype.UUID
	at, err := strconv.ParseInt(raw, 10, 64)
	if len(key) != 32 || event.Scan(id) != nil || event.String() != id || err != nil ||
		strconv.FormatInt(at, 10) != raw || at < now-300 || at > now+300 {
		return stageReceipt{}, false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%s.%d.%s", id, at, body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(h.Get("Webhook-Signature"))) {
		return stageReceipt{}, false
	}
	return stageReceipt{id: id, body: body, timestamp: at}, true
}

func TestStageVerifier(t *testing.T) {
	const now = 1760000000
	body := []byte(`{"v": 1}`)
	key := make([]byte, 32)
	headers := http.Header{
		"Webhook-Id":        {"48fd288e-e765-4a36-a959-6d676ea6aa00"},
		"Webhook-Timestamp": {"1760000000"},
		"Webhook-Signature": {"v1,IVxunw/qxJ8XWYqN+Yc3Q2KLiaainFS9M1GvPXq+vZQ="},
	}
	if _, ok := verifyStageRequest(key, headers, body, now); !ok {
		t.Fatal("valid reference signature rejected")
	}
	for name, changed := range map[string]string{
		"Webhook-Id":        "48fd288e-e765-4a36-a959-6d676ea6aa01",
		"Webhook-Timestamp": "1760000001",
		"Webhook-Signature": "v1,invalid",
	} {
		h := headers.Clone()
		h.Set(name, changed)
		if _, ok := verifyStageRequest(key, h, body, now); ok {
			t.Errorf("accepted modified %s", name)
		}
	}
	if _, ok := verifyStageRequest(key, headers, []byte(`{"v":1}`), now); ok {
		t.Fatal("accepted reserialized body")
	}
	for _, at := range []int64{now - 301, now + 301} {
		if _, ok := verifyStageRequest(key, headers, body, at); ok {
			t.Fatal("accepted signature outside clock tolerance")
		}
	}
	headers.Add("Webhook-Signature", headers.Get("Webhook-Signature"))
	if _, ok := verifyStageRequest(key, headers, body, now); ok {
		t.Fatal("accepted ambiguous signature headers")
	}
}
