package webhook

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseCancelsSlowReceiver(t *testing.T) {
	arrived := make(chan struct{})
	server, roots := fixtureTLS(t, testHost, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-r.Context().Done()
	})
	sender := newTestSender(t)
	sender.roots = roots
	sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	var dials atomic.Int32
	dialFixture(t, sender, server, &dials)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := sender.Send(ctx, testURL, testEvent, []byte("{}"), make([]byte, 32))
		result <- err
	}()
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("local receiver did not get the request")
	}
	cancel()
	select {
	case err := <-result:
		if err != errSend || dials.Load() != 1 {
			t.Fatal("expected one cancelled send with a sanitized transport error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled send did not return")
	}
}
