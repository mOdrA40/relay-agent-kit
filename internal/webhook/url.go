package webhook

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

var (
	ErrInvalidURL = errors.New("invalid webhook URL")
	dnsLabel      = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
	numericLabel  = regexp.MustCompile("^(?:[0-9]+|0[xX][0-9A-Fa-f]*)$")
)

// ValidateURL performs syntax and literal-address checks only. Every delivery
// must independently resolve, validate and pin the actual dial destination.
func ValidateURL(raw string) error {
	if len(raw) > 2048 || strings.ContainsAny(raw, "#\\ ") || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return ErrInvalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Opaque != "" {
		return ErrInvalidURL
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return ErrInvalidURL
	}
	host := u.Hostname()
	authority := strings.TrimSuffix(u.Host, ":443")
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || ip.Is4In6() || ip.String() != host || !publicLiteral(ip) {
			return ErrInvalidURL
		}
		if ip.Is6() {
			host = "[" + host + "]"
		}
	} else if !validDNS(host) {
		return ErrInvalidURL
	}
	if authority != host {
		return ErrInvalidURL
	}
	return nil
}

func validDNS(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	// Numeric endings are ambiguous with shortened, octal and hexadecimal IP literals.
	if numericLabel.MatchString(labels[len(labels)-1]) {
		return false
	}
	host = strings.ToLower(host)
	for _, suffix := range []string{"localhost", "local", "internal", "lan", "home", "corp", "arpa", "alt", "example", "example.com", "example.net", "example.org", "invalid", "onion", "test"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	return true
}

// Conservative exclusions from IANA's IPv4/IPv6 special-purpose registries.
// Also reject globally reachable exceptions inside protocol assignments.
var specialPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicLiteral(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	// Restrict IPv6 to allocated global unicast space, excluding translation ranges.
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range specialPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
