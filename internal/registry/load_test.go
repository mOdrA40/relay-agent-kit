//go:build internaldelivery

package registry

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/webhook"
)

func TestReceiverScope(t *testing.T) {
	t.Setenv("RELAY_ENV", "production")
	if _, err := Load(); err == nil || err.Error() != "internal delivery requires the isolated local stack" {
		t.Fatal("expected local-only guard")
	}
	a, b := pgtype.UUID{Valid: true}, pgtype.UUID{Valid: true}
	a.Bytes[0], b.Bytes[0] = 1, 2
	reg := Registry{senders: map[route]*webhook.InternalSender{{a, service}: {}}}
	if reg.Sender(a, service) == nil || reg.Sender(b, service) != nil || reg.Sender(a, service+"/other") != nil {
		t.Fatal("sender must match both tenant and URL")
	}
}
