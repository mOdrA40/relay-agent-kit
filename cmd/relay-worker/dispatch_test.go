package main

import "testing"

func TestDeniedPrefixes(t *testing.T) {
	for _, input := range []string{"", "192.0.2.0/24, 2001:db8::/32"} {
		if _, err := deniedPrefixes(input); err != nil {
			t.Fatal("rejected configured CIDRs")
		}
	}
	for _, input := range []string{"invalid", "192.0.2.1/24", "::ffff:192.0.2.0/120", "192.0.2.0/24,"} {
		if prefixes, err := deniedPrefixes(input); err == nil || len(prefixes) != 0 {
			t.Fatal("invalid configuration did not fail closed")
		}
	}
}
