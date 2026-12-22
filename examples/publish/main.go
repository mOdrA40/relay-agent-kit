// Command publish demonstrates an idempotent publish against local Relay.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	localAPI = "http://127.0.0.1:8080/v1/events"
	key      = "relay-example-order-001"
	payload  = `{"type":"order.created","data":{"order_id":"ord_001"}}`
)

func main() {
	token, err := readToken(os.Getenv("RELAY_EXAMPLE_TOKEN_FILE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Check RELAY_EXAMPLE_TOKEN_FILE and its permissions.")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err = demonstrate(ctx, localAPI, token)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Both publishes returned the same event ID and delivery count.")
}

func readToken(path string) (string, error) {
	invalid := errors.New("invalid token file")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return "", invalid
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return "", invalid
	}
	data, err := io.ReadAll(io.LimitReader(f, 50))
	if err != nil {
		return "", invalid
	}
	token := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(token, "rlk_"))
	if err != nil || !strings.HasPrefix(token, "rlk_") || len(token) != 47 || len(raw) != 32 {
		return "", invalid
	}
	return token, nil
}

func demonstrate(ctx context.Context, endpoint, token string) error {
	client := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 8192},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       7 * time.Second,
	}
	first, err := publish(ctx, client, endpoint, token)
	if err != nil {
		return err
	}
	retry, err := publish(ctx, client, endpoint, token)
	if err != nil {
		return err
	}
	if retry != first {
		return errors.New("publish receipts differ")
	}
	return nil
}

type receipt struct {
	ID    string `json:"event_id"`
	Count int    `json:"delivery_count"`
}

func publish(ctx context.Context, client *http.Client, endpoint, token string) (receipt, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(payload))
	if err != nil {
		return receipt{}, errors.New("invalid publish request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return receipt{}, errors.New("publish outcome unknown, rerun with the same key and bytes")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted {
		return receipt{}, fmt.Errorf("publish returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	result := receipt{Count: -1}
	uuid := regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &result) != nil || !uuid.MatchString(result.ID) || result.Count < 0 {
		return receipt{}, errors.New("invalid publish receipt")
	}
	return result, nil
}
