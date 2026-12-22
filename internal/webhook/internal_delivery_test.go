//go:build internaldelivery

package webhook

import (
	"context"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	serviceHost = "orders.relay.internal"
	serviceURL  = "https://" + serviceHost + "/v1/events"
)

func TestInternalURLsAreDisjoint(t *testing.T) {
	for _, raw := range []string{serviceURL, "https://orders-2.relay.internal/webhooks/payment_success"} {
		if ValidateInternalURL(raw) != nil || ValidateURL(raw) == nil {
			t.Fatal("incorrect service boundary")
		}
	}
	for _, raw := range []string{
		testURL, "http://" + serviceHost + "/hook", "https://orders/hook", "https://10.1.2.3/hook",
		"https://Orders.relay.internal/path", "https://-a.relay.internal/hook", "https://a.b.relay.internal/p",
		"https://user@" + serviceHost + "/path", "https://" + serviceHost + ":443/path",
		serviceURL + "/../x", serviceURL + "/%2e", serviceURL + "//x", serviceURL + "?q", serviceURL + "#",
		serviceURL + "\\path", serviceURL + strings.Repeat("x", 2048),
	} {
		if ValidateInternalURL(raw) == nil {
			t.Fatal("accepted noncanonical service URL")
		}
	}
}

func TestInternalConfiguration(t *testing.T) {
	server, _ := fixtureTLS(t, serviceHost, http.NotFound)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	for _, addr := range []string{"::ffff:10.0.0.2", "fd00::1", "127.0.0.1", "169.254.169.254", "1.1.1.1", "100.64.0.1"} {
		if _, err := NewInternalSender(ca, serviceHost, netip.MustParseAddr(addr)); err != ErrDestination {
			t.Fatal("expected RFC1918-only pin")
		}
	}
	ip := netip.MustParseAddr("172.17.0.4")
	for _, data := range [][]byte{nil, []byte("invalid"), append([]byte("extra"), ca...), append(ca, ca...)} {
		if _, err := NewInternalSender(data, serviceHost, ip); err != ErrDestination {
			t.Fatal("invalid CA accepted")
		}
	}
	if _, err := NewInternalSender(ca, serviceHost+"/wrong", ip); err != ErrDestination {
		t.Fatal("invalid service name accepted")
	}
}

func TestInternalSenderPinsAndRevalidates(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	var requests, dials, lookups atomic.Int32
	server, _ := fixtureTLS(t, serviceHost, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.TLS.ServerName != serviceHost || r.Host != serviceHost || r.Header.Get("Webhook-Id") != testEvent ||
			!strings.HasPrefix(r.Header.Get("Webhook-Signature"), "v1,") {
			t.Error("wrong TLS identity or signature metadata")
		}
		w.Header().Set("Location", serviceURL+"/other")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	ip := netip.MustParseAddr("10.15.0.7")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	s, err := NewInternalSender(ca, serviceHost, ip)
	if err != nil {
		t.Fatal(err)
	}
	s.base.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != serviceHost+"." {
			t.Error("expected absolute lookup")
		}
		switch lookups.Add(1) {
		case 1:
			return []netip.Addr{ip}, nil
		case 2:
			return []netip.Addr{ip, netip.MustParseAddr("10.15.0.8")}, nil
		case 3:
			return []netip.Addr{ip, netip.MustParseAddr("169.254.169.254")}, nil
		case 4:
			return []netip.Addr{netip.MustParseAddr("::ffff:10.15.0.7")}, nil
		case 5:
			return []netip.Addr{ip}, errors.New("partial DNS")
		default:
			return nil, nil
		}
	}
	s.base.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		if network != "tcp" || address != "10.15.0.7:443" {
			t.Error("socket did not target configured IP")
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	send := func(raw string) (Response, error) {
		return s.Send(t.Context(), raw, testEvent, []byte("{}"), make([]byte, 32))
	}
	if _, err := send("https://other.relay.internal/hook"); err != ErrDestination {
		t.Fatal("different service accepted")
	}
	if resp, err := send(serviceURL); err != nil || resp.Status != 307 {
		t.Fatal("redirect should stop after a single POST")
	}
	for range 5 {
		if _, err := send(serviceURL); err != ErrDestination {
			t.Fatal("invalid DNS response allowed")
		}
	}
	if dials.Load() != 1 || requests.Load() != 1 || lookups.Load() != 6 {
		t.Fatal("unexpected DNS, dial or request count")
	}
}

func TestInternalTLSIdentity(t *testing.T) {
	server, _ := fixtureTLS(t, "other.relay.internal", func(http.ResponseWriter, *http.Request) {
		t.Error("wrong identity reached receiver")
	})
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	ip := netip.MustParseAddr("192.168.1.2")
	s, err := NewInternalSender(ca, serviceHost, ip)
	if err != nil {
		t.Fatal(err)
	}
	s.base.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return []netip.Addr{ip}, nil }
	s.base.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	if _, err := s.Send(t.Context(), serviceURL, testEvent, []byte("{}"), make([]byte, 32)); err != ErrDestination {
		t.Fatal("wrong TLS identity accepted")
	}
}
