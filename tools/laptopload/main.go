// Command laptopload measures fixed-rate ingestion against a disposable loopback Relay.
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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	prefix = regexp.MustCompile("^[A-Za-z0-9_.-]{1,100}$")
	uuid   = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	err := run(ctx, os.Args[1:], os.Getenv("RELAY_INTERNAL_PORT"), os.Getenv("RELAY_EXAMPLE_TOKEN_FILE"), os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readToken(path string) (string, error) {
	invalid := errors.New("invalid fixture token file")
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
	token := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	raw, decodeErr := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(token, "rlk_"))
	if err != nil || decodeErr != nil || !strings.HasPrefix(token, "rlk_") || len(token) != 47 || len(raw) != 32 {
		return "", invalid
	}
	return token, nil
}

type sample struct {
	sent    bool
	id      string
	latency time.Duration
}

func run(ctx context.Context, args []string, port, path string, out io.Writer) error {
	usage := errors.New("usage: laptopload <payment.batch|payment.slow> <unique-prefix> <rate/s> <count> <fanout>")
	if len(args) != 5 || (args[0] != "payment.batch" && args[0] != "payment.slow") || !prefix.MatchString(args[1]) {
		return usage
	}
	rate, e1 := strconv.Atoi(args[2])
	count, e2 := strconv.Atoi(args[3])
	fanout, e3 := strconv.Atoi(args[4])
	if e1 != nil || e2 != nil || e3 != nil || rate < 1 || rate > 1000 || count < 1 || count > 100000 || count > 900*rate || fanout < 1 || fanout > 100 {
		return usage
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return errors.New("invalid RELAY_INTERNAL_PORT")
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/v1/events", p)
	token, err := readToken(path)
	if err != nil {
		return err
	}
	const parallel = 32
	client := &http.Client{
		Transport:     &http.Transport{MaxResponseHeaderBytes: 8192, MaxIdleConnsPerHost: parallel},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       7 * time.Second,
	}
	defer client.CloseIdleConnections()
	samples := make([]sample, count)
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	started := time.Now()
	// Anchor arrivals to the start, never to the previous response. Missed
	// slots are drops, not extra work queued behind a saturated client.
	for i := range count {
		due := started.Add(time.Second * time.Duration(i) / time.Duration(rate))
		if wait := time.Until(due); wait > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
		if ctx.Err() != nil {
			break
		}
		if time.Since(due) >= time.Second/time.Duration(rate) {
			continue
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-slots }()
				key := args[1] + "-" + strconv.Itoa(i+1)
				before := time.Now()
				id := publish(ctx, client, url, token, args[0], key, fanout)
				samples[i] = sample{true, id, time.Since(before)}
			})
		default:
		}
	}
	wg.Wait()
	return report(out, samples, time.Since(started))
}

func publish(ctx context.Context, client *http.Client, url, token, kind, key string, fanout int) string {
	// kind and key are restricted to JSON-safe ASCII by run.
	body := fmt.Sprintf(`{"type":"%s","data":{"payment_id":"%s","padding":"`, kind, key)
	body += strings.Repeat("x", 1024-len(body)-3) + `"}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted {
		return ""
	}
	var receipt struct {
		ID    string `json:"event_id"`
		Count int    `json:"delivery_count"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &receipt) != nil || !uuid.MatchString(receipt.ID) || receipt.Count != fanout {
		return ""
	}
	return receipt.ID
}

func report(out io.Writer, samples []sample, elapsed time.Duration) error {
	seen := make(map[string]bool, len(samples))
	latencies := make([]time.Duration, 0, len(samples))
	var failed, drops, duplicates int
	for _, s := range samples {
		switch {
		case !s.sent:
			drops++
		case s.id == "":
			failed++
		case seen[s.id]:
			duplicates++
		default:
			seen[s.id] = true
			latencies = append(latencies, s.latency)
		}
	}
	slices.Sort(latencies)
	ms := func(p int) float64 {
		if len(latencies) == 0 {
			return 0
		}
		return float64(latencies[(len(latencies)*p+99)/100-1]) / float64(time.Millisecond)
	}
	_, err := fmt.Fprintf(out, "accepted=%d errors=%d drops=%d duplicates=%d elapsed_s=%.3f p50_ms=%.3f p95_ms=%.3f p99_ms=%.3f\n", len(seen), failed, drops, duplicates, elapsed.Seconds(), ms(50), ms(95), ms(99))
	if err != nil {
		return err
	}
	if len(seen) != len(samples) {
		return errors.New("incomplete or inconsistent publish results")
	}
	return nil
}
