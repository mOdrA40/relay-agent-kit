package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// This local receiver exercises the verification and deduplication contract.
// The map represents one subscription in this fixture.
func TestDemoReceiverVerifiesAndDeduplicates(t *testing.T) {
	key := make([]byte, 32)
	const now = 300
	var mu sync.Mutex
	seen := map[string]struct{}{}
	receiver, roots := fixtureTLS(t, testHost, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 300<<10))
		id := r.Header.Get("Webhook-Id")
		stamp := r.Header.Get("Webhook-Timestamp")
		seconds, stampErr := strconv.ParseInt(stamp, 10, 64)
		encoded, versionOK := strings.CutPrefix(r.Header.Get("Webhook-Signature"), "v1,")
		actual, b64Err := base64.StdEncoding.DecodeString(encoded)
		expected := hmac.New(sha256.New, key)
		_, _ = io.WriteString(expected, id+"."+stamp+".")
		expected.Write(body)
		if err != nil || stampErr != nil || id == "" || seconds <= now-300 || seconds > now+300 ||
			!versionOK || b64Err != nil || !hmac.Equal(expected.Sum(nil), actual) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, duplicate := seen[id]; !duplicate {
			seen[id] = struct{}{}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	sender := newTestSender(t)
	sender.roots = roots
	sender.now = func() time.Time { return time.Unix(now, 0) }
	sender.lookup = func(_ context.Context, _, _ string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	var dials atomic.Int32
	dialFixture(t, sender, receiver, &dials)
	body := []byte("{ \"demo\": true }")
	for range 2 {
		response, err := sender.Send(t.Context(), testURL, testEvent, body, key)
		if err != nil || response.Status != http.StatusNoContent {
			t.Fatal("fixture rejected a valid signature")
		}
	}
	bad := make([]byte, 32)
	bad[0] = 1
	if response, err := sender.Send(t.Context(), testURL, testEvent, body, bad); err != nil || response.Status != http.StatusUnauthorized {
		t.Fatal("fixture accepted mismatched secret")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || dials.Load() != 3 {
		t.Fatal("expected three local attempts and one accepted event")
	}
}
