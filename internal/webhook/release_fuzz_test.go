package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func FuzzDestinationPolicy(f *testing.F) {
	for _, seed := range []string{"https://hooks.relay-demo.com/a?b=c", "https://1.1.1.1:443", "https://[2606:4700:4700::1111]/", "https://127.0.0.1", "https://localhost", "http://hooks.relay-demo.com"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 8192 {
			return
		}
		if ValidateURL(input) != nil {
			return
		}
		u, err := url.Parse(input)
		if err != nil || len(input) > 2048 || u.Scheme != "https" || u.Opaque != "" || u.User != nil ||
			u.Fragment != "" || strings.ContainsRune(input, '#') || u.Hostname() == "" || (u.Port() != "" && u.Port() != "443") {
			t.Fatal("accepted destination violates required URL properties")
		}
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil &&
			(!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is4In6() || ip.Zone() != "") {
			t.Fatal("accepted prohibited IP literal")
		}
	})
}

func FuzzRetryAfterBounds(f *testing.F) {
	for _, seed := range []string{"0", "23", "86400", "86401", "9999999999999999999", "Tue, 15 Dec 2026 00:01:00 GMT", ""} {
		f.Add(seed)
	}
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 8192 {
			return
		}
		got := retryAfter([]string{input}, now)
		if got < 0 || got > 24*time.Hour {
			t.Fatal("Retry-After exceeded its allowed range")
		}
		if retryAfter([]string{input, input}, now) != 0 {
			t.Fatal("multiple Retry-After fields were accepted")
		}
		trimmed := strings.Trim(input, " \t")
		if n, err := strconv.ParseUint(trimmed, 10, 64); err == nil && got != time.Duration(min(n, 86400))*time.Second {
			t.Fatal("delta seconds parsed incorrectly")
		}
	})
}

func FuzzSignatureReference(f *testing.F) {
	f.Add("00000000-0000-4000-8000-000000000000", int64(1), []byte("{ \"value\": 1 }"), []byte("fixture"))
	f.Add("", int64(-1), []byte{0, 255, 128}, []byte{})
	f.Fuzz(func(t *testing.T, id string, unix int64, body, key []byte) {
		if len(id) > 128 || len(body) > 8192 || len(key) > 256 {
			return
		}
		mac := hmac.New(sha256.New, key)
		_, _ = fmt.Fprintf(mac, "%s.%d.%s", id, unix, body)
		expected := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if signature(key, id, unix, body) != expected {
			t.Fatal("wire signature differs from the independent reference")
		}
	})
}
