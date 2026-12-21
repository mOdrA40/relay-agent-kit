//go:build integration && staging

package webhook

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

// Only a test binary can substitute resolution and the final socket.
func NewStageSender(t *testing.T, target string, leaf []byte) (*Sender, *atomic.Int32) {
	t.Helper()
	addr, err := netip.ParseAddrPort(target)
	if err != nil || !addr.Addr().IsLoopback() {
		t.Fatal("expected loopback receiver")
	}
	cert, err := x509.ParseCertificate(leaf)
	if err != nil {
		t.Fatal("invalid receiver certificate")
	}
	s, err := NewSender([]netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")})
	if err != nil {
		t.Fatal(err)
	}
	s.roots = x509.NewCertPool()
	s.roots.AddCert(cert)
	pinned := netip.MustParseAddr("1.1.1.1")
	s.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network == "ip" {
			switch host {
			case "hooks.relay-demo.com.", "wrong.relay-demo.com.":
				return []netip.Addr{pinned}, nil
			case "mixed.relay-demo.com.":
				return []netip.Addr{pinned, netip.MustParseAddr("127.0.0.1")}, nil
			case "denied.relay-demo.com.":
				return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
			}
		}
		t.Error("unexpected DNS lookup")
		return nil, errors.New("unexpected DNS lookup")
	}
	var calls atomic.Int32
	s.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "1.1.1.1:443" {
			t.Error("unexpected pin")
			return nil, ErrDestination
		}
		calls.Add(1)
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}
	return s, &calls
}
