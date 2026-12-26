package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPublish(t *testing.T) {
	token := "rlk_" + strings.Repeat("A", 43)
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	const ok = `{"event_id":"00000000-0000-4000-8000-000000000001","delivery_count":2}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		pass   bool
	}{
		{"accepted", 202, ok, true},
		{"redirect", 307, "", false},
		{"invalid status", 200, ok, false},
		{"quota", 429, "", false},
		{"wrong fanout", 202, strings.Replace(ok, ":2", ":1", 1), false},
		{"bad ID", 202, strings.Replace(ok, "0000", "zzzz", 1), false},
		{"trailing", 202, ok + ok, false},
		{"oversize", 202, ok + strings.Repeat(" ", 4096), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil || len(data) != 1024 || !json.Valid(data) || !bytes.Contains(data, []byte("payment.batch")) ||
					r.URL.Path != "/v1/events" || r.Method != "POST" || r.Header.Get("Idempotency-Key") != "test-1" || r.Header.Get("Authorization") != "Bearer "+token {
					t.Error("invalid request")
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			_, port, err := net.SplitHostPort(server.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err = run(t.Context(), []string{"payment.batch", "test", "1", "1", "2"}, port, path, &out)
			if (err == nil) != tc.pass || strings.Contains(out.String(), token) {
				t.Fatalf("error=%v report=%s", err, out.String())
			}
			if tc.pass && !strings.Contains(out.String(), "accepted=1 errors=0 drops=0 duplicates=0") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestReport(t *testing.T) {
	var out bytes.Buffer
	err := report(&out, []sample{{true, "a", time.Millisecond}, {true, "b", 2 * time.Millisecond}, {true, "a", 0}, {true, "", 0}, {}}, time.Second)
	if err == nil || out.String() != "accepted=2 errors=1 drops=1 duplicates=1 elapsed_s=1.000 p50_ms=1.000 p95_ms=2.000 p99_ms=2.000\n" {
		t.Fatalf("%v %s", err, out.String())
	}
}

func TestRejectArguments(t *testing.T) {
	for i, v := range []string{"other", "bad\nkey", "0", "100001", "-1", "8080/redirect"} {
		args := []string{"payment.slow", "test", "5", "10", "1", "8181"}
		args[i] = v
		err := run(t.Context(), args[:5], args[5], "", io.Discard)
		if err == nil || strings.Contains(err.Error(), "token") {
			t.Errorf("invalid argument %d not rejected", i)
		}
	}
}
