package worker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type testQueue struct {
	claim        func(context.Context, int32, time.Duration) ([]store.Claim, error)
	dispatchable func(context.Context, store.Claim, time.Duration) (bool, bool, error)
	finalize     func(context.Context, store.Claim, store.Result) (bool, error)
}

func (q testQueue) Claim(ctx context.Context, limit int32, lease time.Duration) ([]store.Claim, error) {
	return q.claim(ctx, limit, lease)
}

func (q testQueue) Dispatchable(ctx context.Context, claim store.Claim, minRemaining time.Duration) (bool, bool, error) {
	return q.dispatchable(ctx, claim, minRemaining)
}

func (q testQueue) Finalize(ctx context.Context, claim store.Claim, r store.Result) (bool, error) {
	if q.finalize != nil {
		return q.finalize(ctx, claim, r)
	}
	return true, nil
}

func (q testQueue) Reap(context.Context, int32, func(int32) time.Duration) (int, error) {
	return 0, nil
}

func testWorker(t *testing.T, cfg Config, q testQueue, transport TransportFunc, logs io.Writer) *Worker {
	t.Helper()
	w, err := New(q, transport, cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestDispatchGuards(t *testing.T) {
	for _, tc := range []struct {
		name     string
		enabled  bool
		valid    bool
		checkErr error
		want     string
	}{
		{name: "check error", checkErr: errors.New("private check error")},
		{name: "invalid fence", enabled: true},
		{name: "endpoint disabled", valid: true, want: "cancelled"},
		{name: "disabled and expired"},
		{name: "success", enabled: true, valid: true, want: "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			var logs bytes.Buffer
			var sent bool
			var outcome string
			q := testQueue{
				dispatchable: func(ctx context.Context, _ store.Claim, d time.Duration) (bool, bool, error) {
					if _, ok := ctx.Deadline(); !ok || d <= cfg.SendTimeout+cfg.DBTimeout {
						t.Fatal("unbounded check or no finalize margin")
					}
					return tc.enabled, tc.valid, tc.checkErr
				},
				finalize: func(ctx context.Context, _ store.Claim, r store.Result) (bool, error) {
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("unbounded finalize")
					}
					outcome = r.Outcome
					return true, nil
				},
			}
			w := testWorker(t, cfg, q, func(ctx context.Context, _ store.Claim) (webhook.Response, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("unbounded send")
				}
				sent = true
				return webhook.Response{Status: 204}, nil
			}, &logs)
			done := w.process(t.Context(), store.Claim{})
			if sent != (tc.want == "success") || outcome != tc.want || done != (tc.want != "") {
				t.Fatalf("sent=%v outcome=%q done=%v", sent, outcome, done)
			}
			if strings.Contains(logs.String(), "private") {
				t.Fatal("queue error exposed")
			}
		})
	}
}

func TestFinalizeFailureIsNotRetried(t *testing.T) {
	var sends, finishes int
	q := testQueue{
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
		finalize: func(_ context.Context, _ store.Claim, r store.Result) (bool, error) {
			finishes++
			if r.Outcome != "retryable" || r.Delay < time.Second || r.Delay > 5*time.Second {
				t.Fatalf("unexpected result %+v", r)
			}
			return false, errors.New("commit unavailable")
		},
	}
	w := testWorker(t, DefaultConfig(), q, func(context.Context, store.Claim) (webhook.Response, error) {
		sends++
		return webhook.Response{Status: 503}, nil
	}, io.Discard)
	if w.process(t.Context(), store.Claim{Attempt: 1}) || sends != 1 || finishes != 1 {
		t.Fatalf("unexpected attempts: sends=%d finishes=%d", sends, finishes)
	}
}

func take[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not make progress")
		var zero T
		return zero
	}
}

func TestWorkerRunsOnlyFreeSlotsAndDrains(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	entered := make(chan store.Claim, cfg.Concurrency)
	finished := make(chan store.Claim, cfg.Concurrency)
	release := make(chan struct{})
	var claims atomic.Int32
	q := testQueue{
		claim: func(_ context.Context, limit int32, lease time.Duration) ([]store.Claim, error) {
			if claims.Add(1) != 1 || limit != int32(cfg.Concurrency) || lease != cfg.Lease {
				return nil, errors.New("over-claim")
			}
			items := make([]store.Claim, 0, limit)
			for i := range limit {
				id := pgtype.UUID{Bytes: [16]byte{byte(i)}, Valid: true}
				items = append(items, store.Claim{ID: id, EventID: id, Attempt: 1})
			}
			return items, nil
		},
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
		finalize: func(ctx context.Context, claim store.Claim, r store.Result) (bool, error) {
			if ctx.Err() != nil || r.Outcome != "success" {
				return false, errors.New("unexpected result or no drain")
			}
			finished <- claim
			return true, nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := testWorker(t, cfg, q, func(ctx context.Context, claim store.Claim) (webhook.Response, error) {
		entered <- claim
		select {
		case <-release:
			return webhook.Response{Status: 204}, nil
		case <-ctx.Done():
			return webhook.Response{}, ctx.Err()
		}
	}, io.Discard)
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	a, b := take(t, entered), take(t, entered)
	if a.ID == b.ID || claims.Load() != 1 {
		t.Fatal("duplicate job or excess claims")
	}
	cancel()
	close(release)
	for range 2 {
		take(t, finished)
	}
	if err := take(t, done); err != nil || claims.Load() != 1 {
		t.Fatalf("did not drain cleanly, claims=%d err=%v", claims.Load(), err)
	}
}

func TestWorkerDrainsBatchCommittedDuringShutdown(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	claiming := make(chan struct{}, 1)
	var sent atomic.Int32
	q := testQueue{
		claim: func(ctx context.Context, limit int32, _ time.Duration) ([]store.Claim, error) {
			if limit != int32(cfg.Concurrency) {
				return nil, errors.New("incorrect claim capacity")
			}
			claiming <- struct{}{}
			<-ctx.Done()
			return []store.Claim{{Attempt: 1}, {Attempt: 1}}, nil
		},
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := testWorker(t, cfg, q, func(ctx context.Context, _ store.Claim) (webhook.Response, error) {
		if ctx.Err() != nil {
			return webhook.Response{}, ctx.Err()
		}
		sent.Add(1)
		return webhook.Response{Status: 204}, nil
	}, io.Discard)
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	take(t, claiming)
	cancel()
	if err := take(t, done); err != nil || sent.Load() != 2 {
		t.Fatalf("committed batch drain sent=%d err=%v", sent.Load(), err)
	}
}

func TestWorkerRefillsOnlyReleasedSlot(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	limits := make(chan int32, 2)
	entered := make(chan int32, 3)
	releaseFirst := make(chan struct{})
	releaseRemaining := make(chan struct{})
	var calls int
	q := testQueue{
		claim: func(_ context.Context, limit int32, _ time.Duration) ([]store.Claim, error) {
			calls++
			switch calls {
			case 1:
				limits <- limit
				return []store.Claim{{Attempt: 1}, {Attempt: 2}}, nil
			case 2:
				limits <- limit
				return []store.Claim{{Attempt: 3}}, nil
			default:
				return nil, errors.New("unexpected claim")
			}
		},
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := testWorker(t, cfg, q, func(ctx context.Context, c store.Claim) (webhook.Response, error) {
		entered <- c.Attempt
		release := releaseRemaining
		if c.Attempt == 1 {
			release = releaseFirst
		}
		select {
		case <-release:
			return webhook.Response{Status: 204}, nil
		case <-ctx.Done():
			return webhook.Response{}, ctx.Err()
		}
	}, io.Discard)
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	if limit := take(t, limits); limit != 2 {
		t.Errorf("initial claim limit = %d, want 2", limit)
	}
	take(t, entered)
	take(t, entered)
	close(releaseFirst)
	if limit := take(t, limits); limit != 1 {
		t.Errorf("replacement claim limit = %d, want 1", limit)
	}
	if attempt := take(t, entered); attempt != 3 {
		t.Errorf("replacement attempt = %d, want 3", attempt)
	}
	cancel()
	close(releaseRemaining)
	if err := take(t, done); err != nil || calls != 2 {
		t.Fatalf("claims=%d, drain error=%v", calls, err)
	}
}

func TestWorkerCancelsBlockedSendAtDrainDeadline(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	cfg.DrainTimeout = 20 * time.Millisecond
	began := make(chan struct{}, 1)
	var finalized atomic.Bool
	q := testQueue{
		claim: func(context.Context, int32, time.Duration) ([]store.Claim, error) {
			return []store.Claim{{Attempt: 1}}, nil
		},
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
		finalize: func(context.Context, store.Claim, store.Result) (bool, error) {
			finalized.Store(true)
			return true, nil
		},
	}
	w := testWorker(t, cfg, q, func(ctx context.Context, _ store.Claim) (webhook.Response, error) {
		began <- struct{}{}
		<-ctx.Done()
		return webhook.Response{}, ctx.Err()
	}, io.Discard)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	take(t, began)
	cancel()
	if err := take(t, done); !errors.Is(err, ErrDrainTimeout) {
		t.Fatalf("drain error = %v", err)
	}
	if finalized.Load() {
		t.Fatal("forced shutdown must leave the attempt for lease recovery")
	}
}

func TestRejectInvalidConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Lease = cfg.SendTimeout + cfg.DBTimeout + leaseMargin
	transport := TransportFunc(func(context.Context, store.Claim) (webhook.Response, error) {
		return webhook.Response{Status: 204}, nil
	})
	if _, err := New(testQueue{}, transport, cfg, slog.Default()); err == nil {
		t.Fatal("accepted invalid lease")
	}
}

func TestLeaseMillisecondHeadroom(t *testing.T) {
	for _, tc := range []struct {
		lease, extra time.Duration
		valid        bool
	}{
		{16*time.Second + 500*time.Microsecond, 0, false},
		{16*time.Second + time.Millisecond, 500 * time.Microsecond, false},
		{16*time.Second + 2*time.Millisecond, 500 * time.Microsecond, true},
		{30 * time.Second, 0, true},
	} {
		cfg := DefaultConfig()
		cfg.Lease = tc.lease
		cfg.DBTimeout += tc.extra
		if (ValidateConfig(cfg) == nil) != tc.valid {
			t.Errorf("lease %s, extra DB timeout %s: want valid=%v", tc.lease, tc.extra, tc.valid)
		}
	}
}
