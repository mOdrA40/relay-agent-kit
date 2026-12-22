//go:build internaldelivery

// Package registry validates the operator's local delivery allowlist.
package registry

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/webhook"
)

const MaxBytes = 1 << 20

type Entry struct {
	TenantID pgtype.UUID
	URL      string
	IP       netip.Addr
	Events   []string
}

type route struct {
	tenant pgtype.UUID
	url    string
}

type Registry struct {
	senders map[route]*webhook.InternalSender
	entries []Entry
	index   map[route]int
}

// Parse rejects the entire document on ambiguity. Never propagate parser
// diagnostics containing raw operator input to the service logs.
func Parse(data []byte, subnet netip.Prefix) (*Registry, error) {
	if !subnet.Addr().Is4() || !subnet.Addr().IsPrivate() || subnet.Bits() != 24 || subnet != subnet.Masked() {
		return nil, errors.New("expected a private IPv4 /24 network")
	}
	var rows []struct {
		Tenant string   `json:"tenant_id"`
		URL    string   `json:"url"`
		IP     string   `json:"ip"`
		Events []string `json:"event_types"`
	}
	if len(data) > MaxBytes || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) ||
		json.Unmarshal(data, &rows, json.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("invalid registry JSON")
	}
	reg := &Registry{index: make(map[route]int, len(rows))}
	hosts := make(map[string]netip.Addr)
	assigned := make(map[pgtype.UUID]map[string]bool)
	for i, row := range rows {
		var tenant pgtype.UUID
		if tenant.Scan(row.Tenant) != nil || !tenant.Valid || tenant.String() != row.Tenant || tenant.Bytes == [16]byte{} {
			return nil, fmt.Errorf("invalid tenant in entry %d", i+1)
		}
		if assigned[tenant] == nil {
			assigned[tenant] = make(map[string]bool)
		}
		if len(assigned[tenant]) >= 100 || !validEvents(row.Events) {
			return nil, fmt.Errorf("invalid subscriptions or endpoint count in entry %d", i+1)
		}
		ip, err := netip.ParseAddr(row.IP)
		if err != nil || !ip.Is4() || !subnet.Contains(ip) || ip.As4()[3] < 10 || ip.As4()[3] == 255 {
			return nil, fmt.Errorf("invalid receiver address in entry %d", i+1)
		}
		u, err := url.Parse(row.URL)
		if err != nil || webhook.ValidateInternalURL(row.URL) != nil {
			return nil, fmt.Errorf("invalid receiver URL in entry %d", i+1)
		}
		key := route{tenant, row.URL}
		if assigned[tenant][u.Host] || (hosts[u.Host].IsValid() && hosts[u.Host] != ip) {
			return nil, fmt.Errorf("duplicate route or conflicting address in entry %d", i+1)
		}
		hosts[u.Host] = ip
		assigned[tenant][u.Host] = true
		reg.index[key] = i
		reg.entries = append(reg.entries, Entry{TenantID: tenant, URL: row.URL, IP: ip, Events: row.Events})
	}
	return reg, nil
}

// Lookup requires both the authenticated tenant and the exact destination.
func (r *Registry) Lookup(tenant pgtype.UUID, rawURL string) (netip.Addr, bool) {
	i, ok := r.index[route{tenant, rawURL}]
	if !ok {
		return netip.Addr{}, false
	}
	return r.entries[i].IP, true
}

// Entries returns a private copy in declaration order.
func (r *Registry) Entries() []Entry {
	out := slices.Clone(r.entries)
	for i := range out {
		out[i].Events = slices.Clone(out[i].Events)
	}
	return out
}

var eventType = regexp.MustCompile(`^[a-zA-Z0-9_]+(\.[a-zA-Z0-9_]+)*$`)

func validEvents(events []string) bool {
	if len(events) == 0 || len(events) > 50 {
		return false
	}
	seen := make(map[string]bool, len(events))
	for _, event := range events {
		if len(event) > 128 || !eventType.MatchString(event) || seen[event] {
			return false
		}
		seen[event] = true
	}
	return true
}
