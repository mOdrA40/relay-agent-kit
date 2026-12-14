// Package health provides the private process probes shared by API and worker.
package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Run serves probes, or performs the container's local liveness check.
func Run(ctx context.Context, addr string, args []string) error {
	return RunWithReadiness(ctx, addr, args, nil)
}

func RunWithReadiness(ctx context.Context, addr string, args []string, ready func(context.Context) error) error {
	bind, err := parseAddr(addr)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		path := ""
		switch args[0] {
		case "healthcheck":
			path = "/healthz"
		case "readycheck":
			path = "/readyz"
		case "metricscheck":
			path = "/metrics"
		}
		if path != "" {
			return probe(ctx, bind, path)
		}
	}
	if len(args) != 0 {
		return errors.New("invalid probe command")
	}
	listener, err := Listen(ctx, bind.String())
	if err != nil {
		return err
	}
	return Serve(ctx, listener, ready, nil)
}

func parseAddr(addr string) (netip.AddrPort, error) {
	if addr == "" {
		addr = "127.0.0.1:9090"
	}
	bind, err := netip.ParseAddrPort(addr)
	if err != nil || !bind.Addr().IsLoopback() || bind.Addr().Zone() != "" || bind.Port() == 0 {
		return netip.AddrPort{}, errors.New("RELAY_METRICS_ADDR must be a loopback IP and nonzero port")
	}
	return bind, nil
}

// Listen validates and binds the private listener before application work starts.
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	bind, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", bind.String())
	if err != nil {
		return nil, fmt.Errorf("listen for health checks: %w", err)
	}
	return listener, nil
}

func handler(ready func(context.Context) error, metrics http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if ready != nil && ready(ctx) == nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "not ready", http.StatusServiceUnavailable)
	})
	if metrics != nil {
		mux.Handle("GET /metrics", metrics)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			http.Error(w, "unexpected request body", http.StatusRequestEntityTooLarge)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Serve owns the listener and drains active probes on cancellation.
func Serve(ctx context.Context, listener net.Listener, ready func(context.Context) error, metrics http.Handler) error {
	server := &http.Server{
		Handler:           handler(ready, metrics),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       3 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8192,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return fmt.Errorf("serve health checks: %w", err)
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return fmt.Errorf("stop health server: %w", err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve health checks: %w", err)
		}
		return nil
	}
}

func probe(ctx context.Context, bind netip.AddrPort, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+bind.String()+path, nil)
	if err != nil {
		return fmt.Errorf("create local probe: %w", err)
	}
	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("probe local process: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected probe status %d", resp.StatusCode)
	}
	return nil
}
