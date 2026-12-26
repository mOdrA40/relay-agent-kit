package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	sampleID   = "00000000-0000-4000-8000-000000000001"
	sampleTime = 1780000000
)

func sample(t *testing.T) (*receiver, *bytes.Buffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	key := "whsec_" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := os.WriteFile(path, []byte(key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out := new(bytes.Buffer)
	// Handler-only fixture. PostgreSQL atomicity is tested in tests/integration/internal.sh.
	var mu sync.Mutex
	applied := make(map[string]bool)
	apply := func(_ context.Context, id, kind string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if done, seen := applied[id]; done {
			return "duplicate", nil
		} else if !seen && kind == "payment.success" {
			applied[id] = false
			return "retry", nil
		}
		applied[id] = true
		return "applied", nil
	}
	return newReceiver(path, slog.New(slog.NewJSONHandler(out, nil)), func() time.Time { return time.Unix(sampleTime, 0) }, apply), out
}

func signed(body string, ts int) *http.Request {
	r := httptest.NewRequest("POST", "/hooks", strings.NewReader(body))
	mac := hmac.New(sha256.New, make([]byte, 32))
	_, _ = fmt.Fprintf(mac, "%s.%d.%s", sampleID, ts, body)
	r.Header.Set("Webhook-Id", sampleID)
	r.Header.Set("Webhook-Timestamp", strconv.Itoa(ts))
	r.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return r
}

func expect(t *testing.T, h *receiver, r *http.Request, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Body.Len() != 0 {
		t.Fatalf("got %d, want empty %d", w.Code, want)
	}
}

func TestRetryThenConcurrentDedup(t *testing.T) {
	h, logs := sample(t)
	const body = `{"type":"payment.success","data":{"order":"sensitive"}}`
	expect(t, h, signed(body, sampleTime-300), 503)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, signed(body, sampleTime+300))
			if w.Code != 204 {
				t.Error("retry failed")
			}
		})
	}
	wg.Wait()
	log := logs.String()
	if strings.Count(log, `"msg":"applied"`) != 1 || strings.Count(log, `"msg":"duplicate"`) != 7 || strings.Contains(log, "sensitive") || strings.Contains(log, sampleID) {
		t.Fatal("wrong effect count or unsafe marker")
	}
}

func TestReceiverRejectsInvalidRequests(t *testing.T) {
	h, logs := sample(t)
	const body = `{"type":"payment.success"}`
	for _, ts := range []int{sampleTime - 301, sampleTime + 301} {
		expect(t, h, signed(body, ts), 401)
	}
	for _, name := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		r := signed(body, sampleTime)
		r.Header.Add(name, r.Header.Get(name))
		expect(t, h, r, 401)
	}
	r := signed(body, sampleTime)
	r.Header.Set("Webhook-Id", "00000000-0000-4000-8000-000000000002")
	expect(t, h, r, 401)
	changed := signed(body+" ", sampleTime)
	changed.Header = signed(body, sampleTime).Header
	expect(t, h, changed, 401)
	expect(t, h, signed("bad json", sampleTime), 400)
	expect(t, h, signed(strings.Repeat("x", 301<<10), sampleTime), 413)
	expect(t, h, httptest.NewRequest("GET", "/hooks", nil), 404)
	if logs.Len() != 0 {
		t.Error("rejected requests should not log application markers")
	}
	expect(t, h, signed(`{"type":"payment.failed"}`, sampleTime), 400)
	expect(t, h, signed(`{"type":"private-input"}`, sampleTime), 204)
	if strings.Contains(logs.String(), "private-input") {
		t.Error("logged untrusted event type")
	}
	if err := os.WriteFile(h.path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	expect(t, h, signed(body, sampleTime), 503)
}

func TestSlowEffectSurvivesCancellation(t *testing.T) {
	h, logs := sample(t)
	const body = `{"type":"payment.slow"}`
	r := signed(body, sampleTime)
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	h.ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
	expect(t, h, signed(body, sampleTime), 204)
	if !strings.Contains(logs.String(), `"msg":"duplicate"`) {
		t.Fatal("missing dedup after interruption")
	}
}

func TestDatabaseFailureIsRetryableAndRedacted(t *testing.T) {
	h, logs := sample(t)
	h.apply = func(ctx context.Context, _, _ string) (string, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("missing deadline")
		}
		return "", fmt.Errorf("sensitive database details")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, signed(`{"type":"payment.batch"}`, sampleTime))
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Body.Len() != 0 || strings.Contains(logs.String(), "sensitive") {
		t.Fatal("unsafe or non-retryable storage failure")
	}
}
