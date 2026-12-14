package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoutes(t *testing.T) {
	h := handler(nil, nil)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/healthz", 200},
		{"GET", "/readyz", 503},
		{"POST", "/healthz", 405},
		{"POST", "/readyz", 405},
		{"GET", "/metrics", 404},
		{"POST", "/v1/events", 404},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d", w.Code, tc.status)
			}
		})
	}
}

func TestRejectProbeBody(t *testing.T) {
	for _, length := range []int64{-1, 1} {
		req := httptest.NewRequest("GET", "/healthz", strings.NewReader("x"))
		req.ContentLength = length
		w := httptest.NewRecorder()
		handler(nil, nil).ServeHTTP(w, req)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("body with content length %d: status = %d, want 413", length, w.Code)
		}
	}
}

func TestRejectInvalidConfiguration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, addr := range []string{"localhost:9090", ":9090", "0.0.0.0:9090", "[::]:9090", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1"} {
		if err := Run(ctx, addr, nil); err == nil {
			t.Errorf("accepted invalid listen address %q", addr)
		}
	}
	for _, args := range [][]string{{"unknown"}, {"healthcheck", "extra"}} {
		if err := Run(ctx, "", args); err == nil {
			t.Errorf("accepted arguments %q", args)
		}
	}
}

func TestProbeAndShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, listener, nil, nil) }()
	if err := Run(ctx, listener.Addr().String(), []string{"healthcheck"}); err != nil {
		t.Error(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestProbeRejectsRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			http.Redirect(w, r, "/wrong", http.StatusFound)
			return
		}
		t.Error("probe followed redirect or requested wrong path")
	}))
	defer server.Close()
	if err := Run(t.Context(), server.Listener.Addr().String(), []string{"healthcheck"}); err == nil {
		t.Fatal("redirect reported healthy")
	}
}

func TestPrivateReadiness(t *testing.T) {
	for _, status := range []int{200, 503} {
		h := handler(func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing deadline")
			}
			if status == 503 {
				return context.DeadlineExceeded
			}
			return nil
		}, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		if w.Code != status {
			t.Fatalf("got %d want %d", w.Code, status)
		}
	}
}
