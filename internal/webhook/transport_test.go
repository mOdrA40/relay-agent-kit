package webhook

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testHost  = "hooks.relay-demo.com"
	testEvent = "c19bce77-b29c-4264-ad22-db978a964a08"
	testURL   = "https://" + testHost + "/hook?key=private"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, time.December, 14, 10, 0, 0, 250000000, time.UTC)
	for _, tc := range []struct {
		name   string
		values []string
		want   time.Duration
	}{
		{name: "missing"},
		{name: "duplicates", values: []string{"10", "20"}},
		{name: "list", values: []string{"10, 20"}},
		{name: "negative", values: []string{"-20"}},
		{name: "plus", values: []string{"+20"}},
		{name: "decimal", values: []string{"10.5"}},
		{name: "invalid after large prefix", values: []string{"9999999999999999999999bad"}},
		{name: "overflow capped", values: []string{"9999999999999999999999"}, want: 24 * time.Hour},
		{name: "whitespace and leading zeroes", values: []string{"\t0013 "}, want: 13 * time.Second},
		{name: "zero", values: []string{"0"}},
		{name: "date", values: []string{now.Add(5 * time.Second).Format(http.TimeFormat)}, want: 4750 * time.Millisecond},
		{name: "obsolete date", values: []string{now.Add(5 * time.Second).Format(time.ANSIC)}, want: 4750 * time.Millisecond},
		{name: "past", values: []string{now.Add(-time.Minute).Format(http.TimeFormat)}},
		{name: "far date capped", values: []string{now.Add(48 * time.Hour).Format(http.TimeFormat)}, want: 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryAfter(tc.values, now); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSendReturnsOnlyBoundedRetryMetadata(t *testing.T) {
	now := time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		status int
		value  string
		want   time.Duration
	}{
		{http.StatusTooManyRequests, "45", 45 * time.Second},
		{http.StatusServiceUnavailable, now.Add(20 * time.Second).Format(http.TimeFormat), 20 * time.Second},
		{http.StatusInternalServerError, "45", 0},
		{http.StatusServiceUnavailable, "opaque fixture data", 0},
	} {
		server, roots := fixtureTLS(t, testHost, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", tc.value)
			w.WriteHeader(tc.status)
		})
		sender := newTestSender(t)
		sender.roots = roots
		sender.now = func() time.Time { return now }
		sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		}
		var dials atomic.Int32
		dialFixture(t, sender, server, &dials)
		got, err := sender.Send(t.Context(), testURL, testEvent, []byte("{}"), make([]byte, 32))
		if err != nil || got != (Response{Status: tc.status, RetryAfter: tc.want}) || dials.Load() != 1 {
			t.Fatalf("unexpected metadata for status %d", tc.status)
		}
	}
}

func newTestSender(t *testing.T, denied ...netip.Prefix) *Sender {
	t.Helper()
	sender, err := NewSender(denied)
	if err != nil {
		t.Fatal(err)
	}
	return sender
}

func TestDialRejectsProhibitedAnswers(t *testing.T) {
	public := netip.MustParseAddr("1.1.1.1")
	for _, tc := range []struct {
		name      string
		addresses []netip.Addr
	}{
		{"empty", nil},
		{"loopback", []netip.Addr{netip.MustParseAddr("127.0.0.1")}},
		{"mixed", []netip.Addr{public, netip.MustParseAddr("10.0.0.1")}},
		{"mapped-private", []netip.Addr{public, netip.MustParseAddr("::ffff:172.16.0.1")}},
		{"mapped-deny", []netip.Addr{public, netip.MustParseAddr("::ffff:9.9.9.9")}},
		{"special-v6", []netip.Addr{public, netip.MustParseAddr("2001:db8::1")}},
		{"zone", []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111%1")}},
		{"invalid", []netip.Addr{{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := newTestSender(t, netip.MustParsePrefix("::ffff:9.9.9.9/128"))
			sender.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
				if network != "ip" || host != testHost+"." {
					t.Error("expected an absolute DNS lookup")
				}
				return tc.addresses, nil
			}
			sender.dial = func(context.Context, string, string) (net.Conn, error) {
				t.Error("prohibited DNS answers proceeded to dial")
				return nil, errors.New("unexpected dial")
			}
			if status, err := sender.Send(t.Context(), testURL, testEvent, []byte("{}"), make([]byte, 32)); status != (Response{}) || !errors.Is(err, ErrDestination) {
				t.Fatal("expected destination rejection")
			}
		})
	}
}

func TestDialPinsLiteral(t *testing.T) {
	sender := newTestSender(t)
	sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("literal triggered DNS")
		return nil, errors.New("unexpected lookup")
	}
	dials := 0
	sender.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials++
		if _, ok := ctx.Deadline(); !ok || network != "tcp" || address != "[2606:4700:4700::1111]:443" {
			t.Fatal("dial was not pinned and bounded")
		}
		return nil, errors.New("private test socket error")
	}
	_, err := sender.dialPinned(t.Context(), "2606:4700:4700::1111", "tcp", "[2606:4700:4700::1111]:443")
	if err != errSend || dials != 1 {
		t.Fatal("expected sanitized socket error")
	}
	for _, address := range []string{"127.0.0.1:443", "[2606:4700:4700::1111]:8443", "invalid"} {
		if _, err := sender.dialPinned(t.Context(), "2606:4700:4700::1111", "tcp", address); err != ErrDestination {
			t.Fatal("unexpected dial target was accepted")
		}
	}
}

func fixtureTLS(t *testing.T, host string, handler http.HandlerFunc) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		DNSNames:              []string{host},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, roots
}

func dialFixture(t *testing.T, sender *Sender, server *httptest.Server, dials *atomic.Int32) {
	t.Helper()
	sender.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "1.1.1.1:443" {
			t.Error("transport dial target was not pinned")
			return nil, errors.New("unexpected dial target")
		}
		dials.Add(1)
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
}

func TestSendUsesOriginalTLSHostAndFreshPinnedSocket(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	body := []byte("{\n \"message\":\"private\"\n}")
	secret := bytes.Repeat([]byte{7}, 32)
	var requests, dials, lookups atomic.Int32
	server, roots := fixtureTLS(t, testHost, func(w http.ResponseWriter, r *http.Request) {
		number := requests.Add(1)
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, body) || r.Host != testHost || r.TLS.ServerName != testHost || r.ProtoMajor != 1 || r.Method != http.MethodPost || r.URL.RawQuery != "key=private" {
			t.Error("wrong TLS identity or request")
		}
		unix := 41 + int64(number)
		if r.Header.Get("Webhook-Id") != testEvent || r.Header.Get("Webhook-Signature") != signature(secret, testEvent, unix, body) || r.Header.Get("Webhook-Timestamp") != strconv.FormatInt(unix, 10) || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept-Encoding") != "" {
			t.Error("wrong outbound headers")
		}
		// Neither valid nor malformed redirects can initiate a second request.
		if number == 1 {
			w.Header().Set("Location", "https://"+testHost+"/secondary")
		} else {
			w.Header().Set("Location", "%invalid")
		}
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	sender := newTestSender(t)
	sender.roots = roots
	var clock atomic.Int64
	clock.Store(41)
	sender.now = func() time.Time { return time.Unix(clock.Add(1), 0) }
	sender.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != testHost+"." {
			t.Error("lookup was not absolute")
		}
		if lookups.Add(1) <= 2 {
			return []netip.Addr{netip.MustParseAddr("::ffff:1.1.1.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	dialFixture(t, sender, server, &dials)
	for range 2 {
		if status, err := sender.Send(t.Context(), testURL, testEvent, body, secret); status.Status != 307 || err != nil {
			t.Fatal("redirect must return its own status")
		}
	}
	if _, err := sender.Send(t.Context(), testURL, testEvent, body, secret); err != ErrDestination {
		t.Fatal("private DNS response on a subsequent attempt was accepted")
	}
	if requests.Load() != 2 || dials.Load() != 2 || lookups.Load() != 3 {
		t.Fatal("unexpected request, dial or lookup count")
	}
}

func TestSendSanitizesTransportError(t *testing.T) {
	sender := newTestSender(t)
	sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	sender.dial = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("sensitive dial details: " + testURL)
	}
	status, err := sender.Send(t.Context(), testURL, testEvent, []byte("{}"), make([]byte, 32))
	if status != (Response{}) || err != errSend || errors.Unwrap(err) != nil {
		t.Fatal("transport did not return a sanitized standalone error")
	}
}

func TestSendRejectsTLSNameMismatch(t *testing.T) {
	server, roots := fixtureTLS(t, "other.relay-demo.com", func(http.ResponseWriter, *http.Request) { t.Error("TLS mismatch reached HTTP") })
	sender := newTestSender(t)
	sender.roots = roots
	sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	var dials atomic.Int32
	dialFixture(t, sender, server, &dials)
	if status, err := sender.Send(t.Context(), testURL, testEvent, []byte("{}"), make([]byte, 32)); status != (Response{}) || err != ErrDestination {
		t.Fatal("TLS mismatch must produce a sanitized rejection")
	}
}

func TestSendLimitsResponseBody(t *testing.T) {
	release := make(chan struct{})
	server, roots := fixtureTLS(t, testHost, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, strings.Repeat("x", responseLimit))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error("fixture failed to flush")
		}
		// Keep body open so the test detects reading past the cap.
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	sender := newTestSender(t)
	sender.roots = roots
	sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	var dials atomic.Int32
	dialFixture(t, sender, server, &dials)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		defer close(done)
		if status, err := sender.Send(ctx, testURL, testEvent, []byte("{}"), make([]byte, 32)); status.Status != 202 || err != nil {
			t.Error("expected accepted response")
		}
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Error("response reader waited past its byte limit")
		cancel()
		<-done
	}
}
