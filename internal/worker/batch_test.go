package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type testSuccessQueue struct {
	testQueue
	write func(context.Context, []store.Claim, []int32) ([]bool, error)
}

func (q testSuccessQueue) FinalizeSuccesses(ctx context.Context, claims []store.Claim, statuses []int32) ([]bool, error) {
	return q.write(ctx, claims, statuses)
}

func TestWorkerDrainsSuccessesAfterCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Concurrency = 2
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		commit := make(chan struct{})
		var claims, batches int
		q := testSuccessQueue{
			testQueue: testQueue{
				claim: func(context.Context, int32, time.Duration) ([]store.Claim, error) {
					claims++
					if claims > 1 {
						return nil, errors.New("slot released before commit")
					}
					return []store.Claim{{Attempt: 1}, {Attempt: 2}}, nil
				},
				dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
					return true, true, nil
				},
			},
			write: func(ctx context.Context, items []store.Claim, statuses []int32) ([]bool, error) {
				batches++
				if len(items) != 2 || len(statuses) != 2 || items[0].Attempt == items[1].Attempt {
					t.Error("expected two different claims in one transaction")
				}
				for i, status := range statuses {
					if status != 200+items[i].Attempt {
						t.Error("status detached from claim")
					}
				}
				select {
				case <-commit:
					return []bool{true, false}, nil
				case <-ctx.Done():
					t.Error("shutdown interrupted a pending commit")
					return nil, ctx.Err()
				}
			},
		}
		send := TransportFunc(func(_ context.Context, c store.Claim) (webhook.Response, error) {
			return webhook.Response{Status: 200 + int(c.Attempt)}, nil
		})
		w, err := New(q, send, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()
		synctest.Wait()
		if claims != 1 || batches != 1 {
			t.Errorf("unexpected claims=%d batches=%d", claims, batches)
		}
		stop()
		synctest.Wait()
		if len(done) != 0 {
			t.Error("worker drained before commit")
		}
		close(commit)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestSuccessBatchPartialTimeoutAndErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := make(chan successRequest)
		q := batchQueue{queue: testQueue{}, requests: requests}
		failure := errors.New("transaction failed")
		calls := 0
		writer := testSuccessQueue{write: func(context.Context, []store.Claim, []int32) ([]bool, error) {
			calls++
			switch calls {
			case 1:
				return []bool{false}, nil
			case 2:
				return nil, failure
			default:
				return nil, nil
			}
		}}
		go writeSuccesses(writer, requests, 32)
		defer close(requests)
		start := time.Now()
		success := store.Result{Outcome: "success", HTTPStatus: 204}
		if ok, err := q.Finalize(t.Context(), store.Claim{}, success); ok || err != nil {
			t.Fatal("stale result applied")
		}
		if time.Since(start) != 2*time.Millisecond {
			t.Fatal("partial batch did not flush at the deadline")
		}
		if ok, err := q.Finalize(t.Context(), store.Claim{}, success); ok || !errors.Is(err, failure) {
			t.Fatal("transaction error lost")
		}
		if ok, err := q.Finalize(t.Context(), store.Claim{}, success); ok || err == nil {
			t.Fatal("malformed result accepted")
		}
		if ok, err := q.Finalize(t.Context(), store.Claim{}, store.Result{Outcome: "retryable"}); !ok || err != nil || calls != 3 {
			t.Fatal("retry passed through success batching")
		}
	})
}
