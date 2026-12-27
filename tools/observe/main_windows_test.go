package main

import "testing"

func TestRefuseUnsafeArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"other"}, {"relayinternal0123456789abcdef0123", "-File"}, {"relayinternal0123456789abcdef0123;foo"}} {
		if run(args) != 2 {
			t.Fatal("accepted unexpected arguments")
		}
	}
}
