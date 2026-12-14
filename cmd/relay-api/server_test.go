package main

import (
	"testing"
	"time"
)

func TestSettings(t *testing.T) {
	addr, d, err := settings("", "")
	if err != nil || addr != "127.0.0.1:8080" || d != 5*time.Second {
		t.Fatal("bad defaults")
	}
	for _, raw := range []string{"0", "-1s", "1us", "11s", "sensitive"} {
		if _, _, err := settings("", raw); err == nil {
			t.Fatal("invalid timeout accepted")
		}
	}
	for _, addr := range []string{"localhost:9999", "127.0.0.1:0", "bad"} {
		if _, _, err := settings(addr, ""); err == nil {
			t.Fatal("invalid bind accepted")
		}
	}
}
