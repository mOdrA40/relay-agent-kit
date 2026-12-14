package main

import "testing"

func TestAdminArguments(t *testing.T) {
	const id = "10000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		args    []string
		tty, ok bool
	}{
		{[]string{"tenant", "create", " "}, false, false},
		{[]string{"tenant", "create", "local"}, false, true},
		{[]string{"key", "create", id}, false, false},
		{[]string{"key", "create", id}, true, true},
		{[]string{"key", "create", "bad"}, true, false},
		{[]string{"key", "revoke", id}, true, false},
		{[]string{"key", "revoke", id, id}, false, true},
		{[]string{"endpoint", "rotate-secret", id, id}, false, false},
		{[]string{"endpoint", "rotate-secret", id, id}, true, true},
	} {
		if _, ok := parse(tc.args, tc.tty); ok != tc.ok {
			t.Errorf("%v tty=%v got %v", tc.args, tc.tty, ok)
		}
	}
}
