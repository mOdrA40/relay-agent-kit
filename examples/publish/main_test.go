package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPublishTwice(t *testing.T) {
	const ok = `{"event_id":"00000000-0000-4000-8000-000000000001","delivery_count":0}`
	for _, tc := range []struct {
		name   string
		status int
		second string
	}{
		{"same", 202, ok},
		{"different", 202, strings.Replace(ok, ":0", ":1", 1)},
		{"missing", 202, strings.Replace(ok, `,"delivery_count":0`, "", 1)},
		{"oversize", 202, ok + strings.Repeat(" ", 4097)},
		{"conflict", 409, "sensitive"},
		{"redirect", 307, "sensitive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != payload || r.Header.Get("Authorization") != "Bearer sensitive" ||
					r.Header.Get("Idempotency-Key") != key || r.Header.Get("Content-Type") != "application/json" ||
					r.URL.Path != "/v1/events" || r.Method != http.MethodPost {
					t.Error("unexpected publish request")
				}
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, ok)
					return
				}
				w.Header().Set("Location", "/sensitive")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.second)
			}))
			defer s.Close()
			err := demonstrate(t.Context(), s.URL+"/v1/events", "sensitive")
			if (err == nil) != (tc.name == "same") || calls.Load() != 2 || (err != nil && strings.Contains(err.Error(), "sensitive")) {
				t.Fatal("unexpected status, request count or diagnostic")
			}
		})
	}
}

func TestTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	token := "rlk_" + strings.Repeat("A", 43)
	for _, data := range []string{token + "\r\n", "invalid", token + "\n\n", token + strings.Repeat("x", 500)} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readToken(path)
		if (err == nil) != (data == token+"\r\n") || (err == nil && got != token) {
			t.Fatal("unexpected token validation")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readToken(path); err == nil {
			t.Fatal("accepted public file")
		}
	}
}
