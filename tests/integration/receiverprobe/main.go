// Command receiverprobe replays one synthetic event on the isolated test network.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	id   = "00000000-0000-4000-8000-000000000015"
	body = `{"type":"payment.batch"}`
)

func main() {
	if len(os.Args) != 2 || !check(os.Args[1]) {
		fmt.Fprintln(os.Stderr, "receiver probe failed")
		os.Exit(1)
	}
}

func check(mode string) bool {
	ca, err := os.ReadFile("/ca.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return false
	}
	raw, err := os.ReadFile("/run/receiver/secret")
	if err != nil {
		return false
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(string(raw)), "whsec_"))
	if err != nil || len(key) != 32 {
		return false
	}
	defer clear(key)
	client := http.Client{
		Transport: &http.Transport{
			TLSClientConfig:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			MaxResponseHeaderBytes: 8192,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "." + body))
	signature := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	post := func(payload, sig string, want int) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://orders.relay.internal/hooks", strings.NewReader(payload))
		if err != nil {
			return false
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Webhook-Id", id)
		req.Header.Set("Webhook-Timestamp", stamp)
		req.Header.Set("Webhook-Signature", sig)
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		return resp.Body.Close() == nil && resp.StatusCode == want
	}
	switch mode {
	case "tamper":
		return post(body+" ", signature, 401) && post(body, signature+"x", 401)
	case "unavailable":
		return post(body, signature, 503)
	case "concurrent":
		var group sync.WaitGroup
		var ok [10]bool
		start := make(chan struct{})
		for i := range ok {
			group.Go(func() {
				<-start
				ok[i] = post(body, signature, 204)
			})
		}
		close(start)
		group.Wait()
		for _, success := range ok {
			if !success {
				return false
			}
		}
		return true
	}
	return false
}
