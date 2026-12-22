package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCLI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	token := "rlk_" + strings.Repeat("A", 43)
	if err := os.WriteFile(path, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	const id = "00000000-0000-4000-8000-000000000001"
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/events" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Content-Type") != "application/json" {
			t.Error("wrong request metadata")
		}
		key := r.Header.Get("Idempotency-Key")
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != fmt.Sprintf(`{"data":{"payment_id":"%s"},"type":"payment.success"}`, key) {
			t.Error("wrong payload")
		}
		switch key {
		case "redirect":
			w.Header().Set("Location", "/unsafe")
			w.WriteHeader(307)
			return
		case "invalid":
			w.WriteHeader(202)
			_, _ = io.WriteString(w, token)
			return
		case "conflict":
			w.WriteHeader(409)
			_, _ = io.WriteString(w, token)
			return
		}
		if i == 1 && key != "single" || i > 1 && key != fmt.Sprintf("bench-%d", i-1) {
			t.Error("wrong idempotency key")
		}
		w.WriteHeader(202)
		_, _ = fmt.Fprintf(w, `{"event_id":"%s","delivery_count":1}`, id)
	}))
	defer s.Close()
	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := run(t.Context(), []string{"payment.success", "single"}, port, path, &out); err != nil || out.String() != id+" 1\n" {
		t.Fatal("wrong single result")
	}
	out.Reset()
	if err := run(t.Context(), []string{"payment.success", "bench", "3"}, port, path, &out); err != nil || !strings.HasPrefix(out.String(), "accepted=3 ") || !strings.Contains(out.String(), " p95_ms=") || calls.Load() != 4 {
		t.Fatal("wrong benchmark")
	}
	for _, key := range []string{"redirect", "invalid", "conflict"} {
		out.Reset()
		err := run(t.Context(), []string{"payment.success", key}, port, path, &out)
		if err == nil || strings.Contains(err.Error(), token) || out.Len() != 0 {
			t.Error("missing or unsafe diagnostic")
		}
	}
	if calls.Load() != 7 {
		t.Fatal("unexpected additional request")
	}
}

func TestInvalidInputs(t *testing.T) {
	for _, args := range [][]string{nil, {"a"}, {"a.", "key"}, {"a", "bad key"}, {"a", "b", "0"}, {"a", "b", "201"}, {"a", strings.Repeat("k", 128), "1"}} {
		if err := run(t.Context(), args, "8181", "", io.Discard); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
			t.Error("invalid arguments accepted")
		}
	}
	if err := run(t.Context(), []string{"a", "key"}, "8181@example.org", "", io.Discard); err == nil || err.Error() != "invalid RELAY_INTERNAL_PORT" {
		t.Error("invalid host accepted")
	}
	if err := run(t.Context(), []string{"a", "key"}, "", "", io.Discard); err == nil || err.Error() != "invalid token file" {
		t.Error("missing token accepted")
	}
}
