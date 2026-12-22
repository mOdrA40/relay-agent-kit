//go:build internaldelivery

package registry

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

const (
	tenantA = "12345678-1234-4234-8234-123456789abc"
	tenantB = "12345678-1234-4234-8234-123456789def"
	service = "https://orders.relay.internal/hooks"
	address = "172.30.80.10"
	entry   = `{"tenant_id":"` + tenantA + `","url":"` + service + `","ip":"` + address + `","event_types":["payment.success"]}`
)

func TestRegistryLookup(t *testing.T) {
	subnet := netip.MustParsePrefix("172.30.80.0/24")
	empty, err := Parse([]byte(" [] "), subnet)
	if err != nil || len(empty.Entries()) != 0 {
		t.Fatal("expected empty registry for initial setup")
	}
	second := strings.NewReplacer(tenantA, tenantB, "/hooks", "/other").Replace(entry)
	reg, err := Parse([]byte("["+entry+","+second+"]"), subnet)
	if err != nil {
		t.Fatal(err)
	}
	rows := reg.Entries()
	if len(rows) != 2 || rows[0].TenantID.String() != tenantA || rows[1].TenantID.String() != tenantB {
		t.Fatal("unexpected config order")
	}
	if ip, ok := reg.Lookup(rows[0].TenantID, service); !ok || ip.String() != address {
		t.Fatal("missing registered endpoint")
	}
	if _, ok := reg.Lookup(rows[1].TenantID, service); ok {
		t.Fatal("foreign tenant authorized")
	}
	if _, ok := reg.Lookup(rows[0].TenantID, service+"/extra"); ok {
		t.Fatal("path prefix accepted")
	}
	rows[0].Events[0], rows[0].URL = "other", ""
	if got := reg.Entries()[0]; got.Events[0] != "payment.success" || got.URL != service {
		t.Fatal("registry mutated through Entries")
	}
}

func TestRejectInvalidRegistry(t *testing.T) {
	subnet := netip.MustParsePrefix("172.30.80.0/24")
	replace := func(from, to string) string { return "[" + strings.Replace(entry, from, to, 1) + "]" }
	bad := []string{
		"", "null", "{}", "[null]", "[] []", `[{"url":null}]`, strings.Repeat(" ", MaxBytes) + "[]",
		replace("tenant_id", "Tenant_ID"), replace(tenantA, "invalid"), replace(tenantA, strings.ToUpper(tenantA)),
		replace(tenantA, "00000000-0000-0000-0000-000000000000"),
		replace(service, service+"?secret=hidden"), replace(service, "http://orders.relay.internal/hooks"),
		replace(`"ip":`, `"ip":"hidden","ip":`), replace(`"ip":`, `"extra":"hidden","ip":`),
		replace(`"payment.success"`, ""), replace("payment.success", "payment..success"),
		replace("payment.success", strings.Repeat("a", 129)), replace("payment.success", `x","x`),
		"[" + entry + "," + entry + "]",
		"[" + entry + "," + strings.Replace(entry, "/hooks", "/other", 1) + "]",
		"[" + entry + "," + strings.NewReplacer(tenantA, tenantB, address, "172.30.80.11").Replace(entry) + "]",
	}
	for _, ip := range []string{"", "172.30.80.0", "172.30.80.9", "172.30.80.255", "172.30.81.10",
		"127.0.0.1", "169.254.169.254", "8.8.8.8", "::ffff:172.30.80.10", "fd00::1"} {
		bad = append(bad, replace(address, ip))
	}
	for i, data := range bad {
		reg, err := Parse([]byte(data), subnet)
		if reg != nil || err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("invalid document %d accepted or leaked", i)
		}
	}
	for _, network := range []string{"172.30.80.0/16", "172.30.80.1/24", "127.0.0.0/24", "8.8.8.0/24", "fd00::/24"} {
		if _, err := Parse([]byte("[]"), netip.MustParsePrefix(network)); err == nil {
			t.Errorf("accepted network %s", network)
		}
	}
}

func TestRegistryLimits(t *testing.T) {
	subnet := netip.MustParsePrefix("172.30.80.0/24")
	var events, entries []string
	for i := range 51 {
		events = append(events, fmt.Sprintf(`"evt.%d"`, i))
	}
	for i := range 101 {
		row := strings.NewReplacer("orders", fmt.Sprintf("orders%d", i), address, fmt.Sprintf("172.30.80.%d", 254-i)).Replace(entry)
		entries = append(entries, row)
	}
	for _, tc := range []struct{ services, events int }{{100, 50}, {101, 50}, {1, 51}} {
		data := "[" + strings.Join(entries[:tc.services], ",") + "]"
		data = strings.Replace(data, `"payment.success"`, strings.Join(events[:tc.events], ","), 1)
		_, err := Parse([]byte(data), subnet)
		if (err == nil) != (tc.services <= 100 && tc.events <= 50) {
			t.Errorf("unexpected result for %+v", tc)
		}
	}
}
