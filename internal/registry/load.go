//go:build internaldelivery

package registry

import (
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/webhook"
)

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || len(b) > MaxBytes {
		return nil, errors.New("invalid internal configuration")
	}
	return b, nil
}

func Load() (*Registry, error) {
	if os.Getenv("RELAY_ENV") != "local" {
		return nil, errors.New("internal delivery requires the isolated local stack")
	}
	subnet, err := netip.ParsePrefix(os.Getenv("RELAY_SERVICE_SUBNET"))
	if err != nil {
		return nil, errors.New("invalid service network")
	}
	data, err := readFile("/registry/services.json")
	if err != nil {
		return nil, err
	}
	r, err := Parse(data, subnet)
	if err != nil {
		return nil, err
	}
	ca, err := readFile("/registry/ca.crt")
	if err != nil {
		return nil, err
	}
	if _, err := webhook.InternalRoots(ca); err != nil {
		return nil, err
	}
	r.senders = make(map[route]*webhook.InternalSender)
	for _, e := range r.entries {
		u, err := url.Parse(e.URL)
		if err != nil {
			return nil, webhook.ErrDestination
		}
		sender, err := webhook.NewInternalSender(ca, u.Hostname(), e.IP)
		if err != nil {
			return nil, err
		}
		r.senders[route{e.TenantID, e.URL}] = sender
	}
	return r, nil
}

func (r *Registry) Sender(tenant pgtype.UUID, rawURL string) *webhook.InternalSender {
	return r.senders[route{tenant, rawURL}]
}
