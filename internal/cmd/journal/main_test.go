package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	hash   = "0123456789012345678901234567890123456789"
	event  = "90821f02-1783-4054-9dd4-a32e737bbccd"
	body   = `{"type":"git.commit","timestamp":"2026-12-26T08:00:00Z","data":{"project":"relay-agent-kit","commit":"` + hash + `"}}`
	nowSec = 1798272000
)

func fixture(t *testing.T) *journal {
	t.Helper()
	key := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(key, []byte("whsec_"+base64.StdEncoding.EncodeToString(make([]byte, 32))+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return &journal{dir: t.TempDir(), secret: key, now: func() time.Time { return time.Unix(nowSec, 0) }}
}

func signed(payload string, at int64, id string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/hooks", strings.NewReader(payload))
	stamp := strconv.FormatInt(at, 10)
	m := hmac.New(sha256.New, make([]byte, 32))
	m.Write([]byte(id + "." + stamp + "." + payload))
	r.Header.Set("Webhook-Id", id)
	r.Header.Set("Webhook-Timestamp", stamp)
	r.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
	return r
}

func status(j *journal, r *http.Request) int {
	w := httptest.NewRecorder()
	j.ServeHTTP(w, r)
	return w.Code
}

func TestCommitConcurrentAndRestart(t *testing.T) {
	j := fixture(t)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if got := status(j, signed(body, nowSec-300, event)); got != 204 {
				t.Errorf("concurrent delivery: %d", got)
			}
		})
	}
	wg.Wait()
	entries, err := os.ReadDir(j.dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != hash+".json" {
		t.Fatal("expected one entry and no temporary files")
	}
	path := filepath.Join(j.dir, hash+".json")
	first, err := os.ReadFile(path)
	var item entry
	if err != nil || json.Unmarshal(first, &item) != nil || item.Project != project || item.WebhookID != event || item.Commit != hash || item.Timestamp.Format(time.RFC3339) != "2026-12-26T08:00:00Z" {
		t.Fatal("invalid record")
	}
	restarted := &journal{dir: j.dir, secret: j.secret, now: j.now}
	if got := status(restarted, signed(strings.Replace(body, "08:00", "08:01", 1), nowSec+300, "10000000-0000-4000-8000-000000000000")); got != 204 {
		t.Fatalf("different event for recorded commit: %d", got)
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, first) {
		t.Fatal("first entry changed")
	}
	for _, corrupt := range []string{"{", strings.Replace(string(first), hash, strings.Repeat("a", 40), 1), strings.Replace(string(first), event, "invalid", 1)} {
		if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
			t.Fatal(err)
		}
		if status(restarted, signed(body, nowSec, event)) != 503 {
			t.Fatal("acknowledged corrupted record")
		}
		if current, err := os.ReadFile(path); err != nil || string(current) != corrupt {
			t.Fatal("overwrote corrupted record")
		}
	}
}

func TestReject(t *testing.T) {
	j := fixture(t)
	for _, test := range []struct {
		name    string
		request *http.Request
		want    int
	}{
		{"expired", signed(body, nowSec-301, event), 401},
		{"future", signed(body, nowSec+301, event), 401},
		{"invalid id", signed(body, nowSec, "not-a-uuid"), 401},
		{"oversized", signed(strings.Repeat(" ", 4097), nowSec, event), 413},
		{"trailing", signed(body+"{}", nowSec, event), 400},
		{"wrong project", signed(strings.Replace(body, project, "other", 1), nowSec, event), 400},
		{"wrong type", signed(strings.Replace(body, "git.commit", "git.tag", 1), nowSec, event), 400},
		{"bad hash", signed(strings.Replace(body, hash, "../bad", 1), nowSec, event), 400},
		{"uppercase", signed(strings.Replace(body, "commit\":", "Commit\":", 1), nowSec, event), 400},
		{"extra field", signed(strings.Replace(body, `"data":`, `"extra":0,"data":`, 1), nowSec, event), 400},
		{"repeated", signed(strings.Replace(body, `"project":`, `"project":"first","project":`, 1), nowSec, event), 400},
		{"null timestamp", signed(strings.Replace(body, `"2026-12-26T08:00:00Z"`, "null", 1), nowSec, event), 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := status(j, test.request); got != test.want {
				t.Fatalf("status %d, expected %d", got, test.want)
			}
		})
	}
	tampered := signed(body, nowSec, event)
	tampered.Header.Set("Webhook-Signature", signed(body+" ", nowSec, event).Header.Get("Webhook-Signature"))
	if status(j, tampered) != 401 {
		t.Fatal("accepted tampering")
	}
	dupe := signed(body, nowSec, event)
	dupe.Header.Add("Webhook-Id", event)
	if status(j, dupe) != 401 {
		t.Fatal("accepted multiple headers")
	}
	if err := os.WriteFile(j.secret, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if status(j, signed(body, nowSec, event)) != 503 {
		t.Fatal("bad key should not acknowledge")
	}
	if entries, err := os.ReadDir(j.dir); err != nil || len(entries) != 0 {
		t.Fatal("invalid requests created entries")
	}
}
