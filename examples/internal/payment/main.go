// Command payment publishes synthetic events to a loopback-only Relay instance.
package main

import (
	"bytes"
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
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	uuid      = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	eventType = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)
	validKey  = regexp.MustCompile(`^[!-~]{1,128}$`)
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	err := run(ctx, os.Args[1:], os.Getenv("RELAY_INTERNAL_PORT"), os.Getenv("RELAY_EXAMPLE_TOKEN_FILE"), os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, port, path string, out io.Writer) error {
	usage := errors.New("usage: payment <event_type> <idempotency_key> [count 1..200]")
	if len(args) < 2 || len(args) > 3 || len(args[0]) > 128 || !eventType.MatchString(args[0]) || !validKey.MatchString(args[1]) {
		return usage
	}
	count := 1
	benchmark := len(args) == 3
	if benchmark {
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 || n > 200 || len(args[1])+len(args[2])+1 > 128 {
			return usage
		}
		count = n
	}
	if port == "" {
		port = "8181"
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return errors.New("invalid RELAY_INTERNAL_PORT")
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/v1/events", p)
	token, err := readToken(path)
	if err != nil {
		return err
	}
	client := &http.Client{
		Transport:     &http.Transport{MaxResponseHeaderBytes: 8192},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       7 * time.Second,
	}
	defer client.CloseIdleConnections()
	latencies := make([]time.Duration, count)
	started := time.Now()
	for i := range count {
		key := args[1]
		if benchmark {
			key += "-" + strconv.Itoa(i+1)
		}
		before := time.Now()
		r, err := publish(ctx, client, endpoint, token, key, args[0])
		latencies[i] = time.Since(before)
		if err != nil {
			return fmt.Errorf("request %d: %w", i+1, err)
		}
		if !benchmark {
			_, err = fmt.Fprintf(out, "%s %d\n", r.ID, r.Count)
			return err
		}
	}
	elapsed := time.Since(started)
	slices.Sort(latencies)
	p95 := latencies[(95*count+99)/100-1]
	_, err = fmt.Fprintf(out, "accepted=%d elapsed_s=%.6f accepted_per_s=%.3f p95_ms=%.3f\n", count, elapsed.Seconds(), float64(count)/elapsed.Seconds(), float64(p95)/float64(time.Millisecond))
	return err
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

type receipt struct {
	ID    string `json:"event_id"`
	Count int    `json:"delivery_count"`
}

func publish(ctx context.Context, client *http.Client, endpoint, token, key, kind string) (receipt, error) {
	payload, err := json.Marshal(map[string]any{"type": kind, "data": map[string]string{"payment_id": key}})
	if err != nil {
		return receipt{}, errors.New("invalid event")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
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

	if err != nil || len(data) > 4096 || json.Unmarshal(data, &result) != nil || !uuid.MatchString(result.ID) || result.Count < 0 || result.Count > 100 {
		return receipt{}, errors.New("invalid publish receipt")
	}
	return result, nil
}
