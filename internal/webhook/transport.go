package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	attemptTimeout = 10 * time.Second
	connectTimeout = 3 * time.Second
	responseLimit  = 4 << 10
)

// ErrDestination reports a destination that cannot be used under the security policy.
var ErrDestination = errors.New("webhook destination rejected")

var errSend = errors.New("webhook transport failed")

type Sender struct {
	denied []netip.Prefix

	// These dependencies are private. The production constructor uses system
	// trust roots and a real dialer. Tests can route pinned sockets to fixtures.
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
	now    func() time.Time
	roots  *x509.CertPool
}

func NewSender(denied []netip.Prefix) (*Sender, error) {
	denied = slices.Clone(denied)
	for i, prefix := range denied {
		if !prefix.IsValid() {
			return nil, errors.New("invalid webhook deny prefix")
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return nil, errors.New("invalid webhook deny prefix")
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		denied[i] = prefix.Masked()
	}
	resolver := &net.Resolver{PreferGo: true, StrictErrors: true}
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: -1}
	return &Sender{denied: denied, lookup: resolver.LookupNetIP, dial: dialer.DialContext, now: time.Now}, nil
}

func (s *Sender) dialPinned(ctx context.Context, expected, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || network != "tcp" || port != "443" || !strings.EqualFold(host, expected) {
		return nil, ErrDestination
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	var addresses []netip.Addr
	if literal, err := netip.ParseAddr(expected); err == nil {
		addresses = []netip.Addr{literal}
	} else {
		// Force an absolute name. The only later socket operation uses a literal.
		addresses, err = s.lookup(ctx, "ip", expected+".")
		if err != nil {
			if len(addresses) != 0 {
				return nil, ErrDestination
			}
			return nil, errSend
		}
	}
	if len(addresses) == 0 {
		return nil, ErrDestination
	}
	var chosen netip.Addr
	for _, addr := range addresses {
		ip := addr.Unmap()
		if addr.Zone() != "" || !publicLiteral(ip) {
			return nil, ErrDestination
		}
		for _, prefix := range s.denied {
			if prefix.Contains(ip) {
				return nil, ErrDestination
			}
		}
		if !chosen.IsValid() {
			chosen = ip
		}
	}
	conn, err := s.dial(ctx, "tcp", net.JoinHostPort(chosen.String(), "443"))
	if err != nil {
		return nil, errSend
	}
	return conn, nil
}

// Response contains only safe, bounded transport metadata.
type Response struct {
	Status     int
	RetryAfter time.Duration
}

// Send issues one signed HTTPS request. Body bytes are sent exactly as stored.
func (s *Sender) Send(parent context.Context, rawURL, eventID string, body, secret []byte) (Response, error) {
	if ValidateURL(rawURL) != nil {
		return Response{}, ErrDestination
	}
	return s.sendSigned(parent, rawURL, eventID, body, secret, s.dialPinned)
}

// sendSigned shares the wire format and HTTP bounds. Callers validate the URL
// first and supply their own policy for the actual dial.
func (s *Sender) sendSigned(parent context.Context, rawURL, eventID string, body, secret []byte,
	dialPinned func(context.Context, string, string, string) (net.Conn, error),
) (Response, error) {
	if len(secret) != 32 {
		return Response{}, ErrDestination
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return Response{}, ErrDestination
	}
	host := u.Hostname()
	ctx, cancel := context.WithTimeout(parent, attemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return Response{}, ErrDestination
	}
	unix := s.now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Webhook-Id", eventID)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(unix, 10))
	req.Header.Set("Webhook-Signature", signature(secret, eventID, unix, body))

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		Protocols: protocols,
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			// This transport is private to the request. Bind cancellation to
			// it explicitly even when net/http starts a detached speculative dial.
			return dialPinned(ctx, host, network, address)
		},
		TLSClientConfig:        &tls.Config{ServerName: host, RootCAs: s.roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    connectTimeout,
		ResponseHeaderTimeout:  connectTimeout,
		MaxResponseHeaderBytes: 16 << 10,
		DisableKeepAlives:      true,
		DisableCompression:     true,
	}
	defer transport.CloseIdleConnections()
	// RoundTrip does not interpret Location, follow redirects, retain cookies,
	// or apply a proxy policy. The transport has no proxy and only one request.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		var header tls.RecordHeaderError
		var alert tls.AlertError
		if errors.Is(err, ErrDestination) || errors.As(err, &cert) || errors.As(err, &header) || errors.As(err, &alert) {
			return Response{}, ErrDestination
		}
		return Response{}, errSend
	}
	defer func() { _ = resp.Body.Close() }()
	result := Response{Status: resp.StatusCode}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		result.RetryAfter = retryAfter(resp.Header.Values("Retry-After"), s.now())
	}
	// The response status already establishes the outcome. A delayed or
	// truncated body cannot turn an acknowledged response into a retry.
	_, _ = io.CopyN(io.Discard, resp.Body, responseLimit)
	return result, nil
}

// retryAfter parses the single field value before discarding the headers.
// Zero also represents a missing, invalid, or already elapsed minimum.
func retryAfter(values []string, now time.Time) time.Duration {
	const limit = 24 * time.Hour
	if len(values) != 1 {
		return 0
	}
	value := strings.Trim(values[0], " \t")
	if value == "" {
		return 0
	}
	var seconds time.Duration
	for i := range len(value) {
		digit := value[i]
		if digit < '0' || digit > '9' {
			date, err := http.ParseTime(value)
			if err != nil {
				return 0
			}
			return min(max(date.Sub(now), 0), limit)
		}
		// Clamp before accumulating more digits. Continue validating the
		// full field so a long decimal prefix cannot hide invalid bytes.
		seconds = min(seconds*10+time.Duration(digit-'0'), limit/time.Second)
	}
	return seconds * time.Second
}
