//go:build integration && staging

package webhook_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

type stageIngress struct {
	base   string
	client *http.Client
}

// The release API listens on loopback inside the isolated staging container.
// Only /v1/ goes through the TLS terminator. There is no environment proxy.
func newStageIngress(t *testing.T) *stageIngress {
	t.Helper()
	backend := &url.URL{Scheme: "http", Host: "127.0.0.1:8080"}
	transport := &http.Transport{ResponseHeaderTimeout: 10 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	quiet := log.New(io.Discard, "", 0)
	proxy := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(backend) },
		Transport: transport,
		ErrorLog:  quiet,
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/", proxy)
	server := httptest.NewUnstartedServer(mux)
	server.Config.ErrorLog = quiet
	server.Config.ReadHeaderTimeout = 3 * time.Second
	server.Config.ReadTimeout = 10 * time.Second
	server.Config.WriteTimeout = 15 * time.Second
	server.StartTLS()
	t.Cleanup(server.Close)

	client := func(roots *x509.CertPool) *http.Client {
		c := &http.Client{
			Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	bad := client(x509.NewCertPool())
	resp, err := bad.Get(server.URL + "/v1/endpoints")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("ingress accepted an untrusted certificate")
	}
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Fatal("ingress did not fail on the untrusted authority")
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	s := &stageIngress{base: server.URL, client: client(roots)}
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		s.request(t, http.MethodGet, "", path, "", "", http.StatusNotFound, nil)
	}
	s.request(t, http.MethodGet, "", "/v1/endpoints", "", "", http.StatusUnauthorized, nil)
	return s
}

func (s *stageIngress) post(t *testing.T, token, path, key, body string, want int, out any) {
	t.Helper()
	s.request(t, http.MethodPost, token, path, key, body, want, out)
}

func (s *stageIngress) request(t *testing.T, method, token, path, key, body string, want int, out any) {
	t.Helper()
	if !strings.HasPrefix(path, "/") {
		t.Fatal("expected an ingress path")
	}
	req, err := http.NewRequestWithContext(t.Context(), method, s.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal("invalid ingress request")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal("ingress request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || resp.StatusCode != want {
		t.Fatalf("expected verified HTTPS with status %d, got %d", want, resp.StatusCode)
	}
	if method == http.MethodPost && resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store on write response")
	}
	if out != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
		if err != nil || len(data) > 1<<20 || json.Unmarshal(data, out) != nil {
			t.Fatal("invalid ingress JSON response")
		}
	}
}
