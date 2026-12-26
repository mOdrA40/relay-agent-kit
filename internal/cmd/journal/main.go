// Command journal records signed Git commit notifications in one private directory.
// One writer owns this directory. The first committed record is the deduplication key.
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	secretPath = "/run/receiver/secret"
	entryDir   = "/entries"
	project    = "relay-agent-kit"
)

var (
	commitID = regexp.MustCompile("^[0-9a-f]{40}$")
	eventID  = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")
)

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "ready" || !ready() {
			os.Exit(1)
		}
		return
	}
	srv := http.Server{
		Addr: ":443", Handler: &journal{dir: entryDir, secret: secretPath, now: time.Now},
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 8 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	if err := srv.ListenAndServeTLS("/tls/server.crt", "/tls/server.key"); err != nil {
		slog.Error("journal server unavailable")
		os.Exit(1)
	}
}

func ready() bool {
	pem, err := os.ReadFile("/ca.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return false
	}
	key := readKey(secretPath)
	defer clear(key)
	info, err := os.Stat(entryDir)
	if err != nil || !info.IsDir() || key == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{RootCAs: roots, ServerName: "journal.relay.internal", MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", "127.0.0.1:443")
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

type journal struct {
	dir, secret string
	now         func() time.Time
	mu          sync.Mutex
}

type entry struct {
	Project   string    `json:"project"`
	Commit    string    `json:"commit"`
	WebhookID string    `json:"webhook_id"`
	Timestamp time.Time `json:"timestamp"`
}

func readKey(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 53))
	defer clear(raw)
	s := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if err != nil || len(s) != 50 || !strings.HasPrefix(s, "whsec_") {
		return nil
	}
	key, err := base64.StdEncoding.Strict().DecodeString(s[6:])
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}

func verified(h http.Header, body, key []byte, now int64) bool {
	for _, header := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		if len(h.Values(header)) != 1 {
			return false
		}
	}
	id, stamp := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp")
	sec, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || !eventID.MatchString(id) || sec < now-300 || sec > now+300 || strconv.FormatInt(sec, 10) != stamp {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(h.Get("Webhook-Signature")))
}

// Require exactly one occurrence of each case-sensitive field, in any order.
func object(raw []byte, fields map[string]any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if opening, err := dec.Token(); err != nil || opening != json.Delim('{') {
		return false
	}
	for dec.More() {
		k, err := dec.Token()
		name, ok := k.(string)
		if err != nil || !ok || fields[name] == nil || dec.Decode(fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	closing, err := dec.Token()
	return err == nil && closing == json.Delim('}') && len(fields) == 0 && dec.Decode(new(any)) == io.EOF
}

func (j *journal) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost || req.RequestURI != "/hooks" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 4096))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	key := readKey(j.secret)
	defer clear(key)
	if key == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !verified(req.Header, body, key, j.now().Unix()) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	item := entry{WebhookID: req.Header.Get("Webhook-Id")}
	var kind string
	var data json.RawMessage
	if !object(body, map[string]any{"type": &kind, "timestamp": &item.Timestamp, "data": &data}) ||
		kind != "git.commit" || item.Timestamp.IsZero() ||
		!object(data, map[string]any{"project": &item.Project, "commit": &item.Commit}) ||
		item.Project != project || !commitID.MatchString(item.Commit) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	item.Timestamp = item.Timestamp.UTC()
	if !j.record(item) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (j *journal) record(item entry) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	path := filepath.Join(j.dir, item.Commit+".json")
	stat, err := os.Lstat(path)
	if err == nil {
		// A publisher may resend the same commit after Relay retention expires.
		// Preserve the original receipt even when the new event ID differs.
		if !stat.Mode().IsRegular() || stat.Size() > 1024 {
			return false
		}
		raw, err := os.ReadFile(path)
		var prior entry
		if err != nil || !object(raw, map[string]any{"project": &prior.Project, "commit": &prior.Commit,
			"webhook_id": &prior.WebhookID, "timestamp": &prior.Timestamp}) ||
			prior.Project != item.Project || prior.Commit != item.Commit ||
			!eventID.MatchString(prior.WebhookID) || prior.Timestamp.IsZero() {
			return false
		}
		return syncDir(j.dir)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	tmp, err := os.CreateTemp(j.dir, ".pending-*")
	if err != nil {
		return false
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = json.NewEncoder(tmp).Encode(item)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return false
	}
	return os.Rename(tmp.Name(), path) == nil && syncDir(j.dir)
}

func syncDir(path string) bool {
	// The deployed receiver is Linux. Native Windows tests cannot fsync a directory.
	if runtime.GOOS == "windows" {
		return true
	}
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync() == nil
}
