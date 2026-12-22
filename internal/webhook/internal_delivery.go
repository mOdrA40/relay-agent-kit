//go:build internaldelivery

package webhook

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

var internalURL = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.relay\.internal(/[A-Za-z0-9_-]+)+$`)

// ValidateInternalURL accepts only a canonical service URI. Authorization
// against the operator registry is separate and must use the entire URI.
func ValidateInternalURL(raw string) error {
	if len(raw) > 2048 || !internalURL.MatchString(raw) {
		return ErrInvalidURL
	}
	return nil
}

// InternalSender binds a single operator-approved service to its private CA
// and exact Docker IP. It is absent from standard release binaries.
type InternalSender struct {
	base *Sender
	host string
	ip   netip.Addr
}

func NewInternalSender(caPEM []byte, host string, ip netip.Addr) (*InternalSender, error) {
	if !ip.Is4() || !ip.IsPrivate() || strings.Contains(host, "/") ||
		ValidateInternalURL("https://"+host+"/check") != nil {
		return nil, ErrDestination
	}
	roots, err := InternalRoots(caPEM)
	if err != nil {
		return nil, err
	}
	base, err := NewSender(nil)
	if err != nil {
		return nil, err
	}
	base.roots = roots
	return &InternalSender{base: base, host: host, ip: ip}, nil
}

func InternalRoots(caPEM []byte) (*x509.CertPool, error) {
	data := bytes.TrimSpace(caPEM)
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 ||
		!bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) || bytes.Count(data, []byte("-----BEGIN ")) != 1 {
		return nil, ErrDestination
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	now := time.Now()
	if err != nil || !ca.IsCA || now.Before(ca.NotBefore) || now.After(ca.NotAfter) {
		return nil, ErrDestination
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return roots, nil
}

func (s *InternalSender) Send(ctx context.Context, rawURL, eventID string, body, secret []byte) (Response, error) {
	if s == nil || s.base == nil || ValidateInternalURL(rawURL) != nil || !strings.HasPrefix(rawURL, "https://"+s.host+"/") {
		return Response{}, ErrDestination
	}
	return s.base.sendSigned(ctx, rawURL, eventID, body, secret, s.dialPinned)
}

func (s *InternalSender) dialPinned(ctx context.Context, expected, network, address string) (net.Conn, error) {
	if expected != s.host || network != "tcp" || address != net.JoinHostPort(s.host, "443") {
		return nil, ErrDestination
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	answers, err := s.base.lookup(ctx, "ip", s.host+".")
	if err != nil && len(answers) == 0 {
		return nil, errSend
	}
	if err != nil || len(answers) == 0 {
		return nil, ErrDestination
	}
	for _, answer := range answers {
		if answer != s.ip {
			return nil, ErrDestination
		}
	}
	conn, err := s.base.dial(ctx, "tcp", net.JoinHostPort(s.ip.String(), "443"))
	if err != nil {
		return nil, errSend
	}
	return conn, nil
}
