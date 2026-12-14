package main

import "testing"

func TestSettings(t *testing.T) {
	addr, err := apiAddress("")
	if err != nil || addr != "127.0.0.1:8080" {
		t.Fatal("bad defaults")
	}
	for _, addr := range []string{"localhost:9999", "127.0.0.1:0", "bad"} {
		if _, err := apiAddress(addr); err == nil {
			t.Fatal("invalid bind accepted")
		}
	}
}
