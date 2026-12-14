package webhook

import (
	"errors"
	"strings"
	"testing"
)

func TestRegistration(t *testing.T) {
	root := "https://hooks.relay-demo.com/"
	for _, raw := range []string{root, "HTTPS://hooks.RELAY-demo.com:443/callback?a=%23%20", "https://1.1.1.1:443", "https://[2606:4700:4700::1111]/", root + strings.Repeat("a", 2048-len(root))} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("valid URL rejected (length %d)", len(raw))
		}
	}
	for _, raw := range []string{"", "http://hooks.relay-demo.com", "//hooks.relay-demo.com", "https:///no-authority", "https://@hooks.relay-demo.com", "https://user:pass@hooks.relay-demo.com", root + "#", root + "#token", root + "?key=%zz", root + "\r\n", root + "a b", root + strings.Repeat("z", 2049-len(root))} {
		if !errors.Is(ValidateURL(raw), ErrInvalidURL) {
			t.Error("unsafe URL accepted or error includes input")
		}
	}
}

func TestInvalidHost(t *testing.T) {
	for _, host := range []string{
		"hooks.relay-demo.com:8443", "hooks.relay-demo.com:", "hooks.relay-demo.com:0443", "[hooks.relay-demo.com]", "[1.1.1.1]",
		"a..com", "abc.", "a_bad.org", "a-.org", "-a.org", strings.Repeat("a", 64) + ".org", "höst.org", "127.1", "2130706433", "0x7f000001", "0177.0.0.1", "0x7f.0x01",
		"localhost", "a.LOCALHOST", "postgres", "a.local", "docker.internal", "a.lan", "a.home.arpa", "a.test", "x.invalid", "a.alt", "a.onion", "example.com", "a.example.net", "a.example.org", "a.example",
		"0.0.0.1", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.169.254", "172.31.255.255", "192.0.0.1", "192.0.2.4", "192.168.0.1", "198.19.1.2", "198.51.100.6", "203.0.113.9", "224.0.0.1", "240.0.0.1",
		"[::]", "[::1]", "[::ffff:127.0.0.1]", "[64:ff9b::1]", "[2001::1]", "[2001:db8::1]", "[2002::1]", "[3fff::1]", "[fc00::1]", "[fe80::1%25eth0]", "[ff02::1]", "[2606:4700:4700::1111%25eth0]", "[2606:4700:4700::0111]",
	} {
		if err := ValidateURL("https://" + host + "/?key=redacted"); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("invalid static host accepted: %s", host)
		}
	}
}
