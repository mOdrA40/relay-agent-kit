// Package worker runs the bounded delivery loop and lease reaper.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
	"relay.local/relay/internal/webhook"
)

type queue interface {
	Claim(context.Context, int32, time.Duration) ([]store.Claim, error)
	Dispatchable(context.Context, store.Claim, time.Duration) (enabled, valid bool, err error)
	Finalize(context.Context, store.Claim, store.Result) (bool, error)
	Reap(context.Context, int32, func(int32) time.Duration) (int, error)
}

// Transport must return promptly after cancellation. Use Claim.EventID as the
// stable webhook identifier on every attempt.
type Transport interface {
	Send(context.Context, store.Claim) (webhook.Response, error)
}

type TransportFunc func(context.Context, store.Claim) (webhook.Response, error)

func (f TransportFunc) Send(ctx context.Context, claim store.Claim) (webhook.Response, error) {
	return f(ctx, claim)
}

type Config struct {
	Concurrency  int
	Lease        time.Duration
	PollInterval time.Duration
	ReapInterval time.Duration
	ReapBatch    int32
	DBTimeout    time.Duration
	SendTimeout  time.Duration
	DrainTimeout time.Duration
}

func DefaultConfig() Config {
	return Config{
		Concurrency: 16, Lease: 30 * time.Second, PollInterval: 250 * time.Millisecond,
		ReapInterval: time.Second, ReapBatch: 32, DBTimeout: 5 * time.Second,
		SendTimeout: 10 * time.Second, DrainTimeout: 21 * time.Second,
	}
}

const leaseMargin = time.Second
const claimBatchLimit = 64

var ErrDrainTimeout = errors.New("delivery drain timeout")

type Worker struct {
	queue     queue
	transport Transport
	cfg       Config
	log       *slog.Logger
	metrics   *telemetry.Metrics
}

func New(q queue, transport Transport, cfg Config, logger *slog.Logger) (*Worker, error) {
	return NewWithMetrics(q, transport, cfg, logger, nil)
}

func NewWithMetrics(q queue, transport Transport, cfg Config, logger *slog.Logger, metrics *telemetry.Metrics) (*Worker, error) {
	if q == nil || transport == nil || logger == nil {
		return nil, errors.New("worker dependencies are required")
	}
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	return &Worker{queue: q, transport: transport, cfg: cfg, log: logger, metrics: metrics}, nil
}

func ValidateConfig(cfg Config) error {
	if cfg.Concurrency < 1 || cfg.Concurrency > 128 || cfg.ReapBatch < 1 || cfg.ReapBatch > 100 ||
		cfg.Lease <= 0 || cfg.Lease > time.Hour ||
		cfg.PollInterval < time.Millisecond || cfg.PollInterval > time.Minute ||
		cfg.ReapInterval < time.Millisecond || cfg.ReapInterval > time.Minute ||
		cfg.DBTimeout <= 0 || cfg.DBTimeout > time.Minute ||
		cfg.SendTimeout <= 0 || cfg.SendTimeout > time.Minute ||
		cfg.DrainTimeout <= 0 || cfg.DrainTimeout > time.Minute ||
		// Claim truncates the lease to milliseconds. Dispatch and signing
		// round the required remaining time up and require strict headroom.
		cfg.Lease.Milliseconds() <= (cfg.SendTimeout+cfg.DBTimeout+leaseMargin+time.Millisecond-1).Milliseconds() {
		return errors.New("invalid worker configuration")
	}
	return nil
}

// Run shares one claim loop across the execution slots and starts a separate
// reaper. Cancellation stops new claims and reaping. Committed claims can
// finish within the configured drain period before their context is canceled.
func (w *Worker) Run(ctx context.Context) error {
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	jobs := make(chan store.Claim, w.cfg.Concurrency)
	completed := make(chan struct{}, w.cfg.Concurrency)
	// Keep the batcher local to this run. It stays alive until all slots
	// have received their commit results, including during shutdown.
	runner := *w
	if batch, ok := w.queue.(successFinalizer); ok && w.cfg.Concurrency > 1 {
		requests := make(chan successRequest)
		runner.queue = &batchQueue{queue: w.queue, requests: requests}
		var writer sync.WaitGroup
		writer.Go(func() { writeSuccesses(batch, requests, min(w.cfg.Concurrency, claimBatchLimit)) })
		defer func() {
			close(requests)
			writer.Wait()
		}()
	}
	var wg sync.WaitGroup
	for range w.cfg.Concurrency {
		wg.Go(func() {
			for claim := range jobs {
				if !runner.process(work, claim) {
					wait(ctx, jitter(w.cfg.PollInterval))
				}
				completed <- struct{}{}
			}
		})
	}
	wg.Go(func() { w.claim(ctx, jobs, completed) })
	wg.Go(func() { w.reap(ctx) })

	<-ctx.Done()
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()
	timer := time.NewTimer(w.cfg.DrainTimeout)
	defer timer.Stop()
	select {
	case <-drained:
		return nil
	case <-timer.C:
		cancel()
		<-drained
		return ErrDrainTimeout
	}
}

func (w *Worker) claim(claims context.Context, jobs chan<- store.Claim, completed <-chan struct{}) {
	defer close(jobs)
	free := w.cfg.Concurrency
	// Keep the aggregate idle poll frequency of the former per-slot loops.
	interval := max(time.Millisecond, w.cfg.PollInterval/time.Duration(w.cfg.Concurrency))
	for claims.Err() == nil {
		if free == 0 {
			select {
			case <-claims.Done():
				return
			case <-completed:
				free++
			}
			continue
		}
		for len(completed) > 0 {
			<-completed
			free++
		}
		ctx, cancel := context.WithTimeout(claims, w.cfg.DBTimeout)
		items, err := w.queue.Claim(ctx, int32(min(free, claimBatchLimit)), w.cfg.Lease)
		cancel()
		if err == nil && len(items) > 0 {
			// Capacity was reserved before claiming. Hand off every committed
			// claim even if shutdown began while the database call completed.
			for _, item := range items {
				jobs <- item
				free--
			}
			continue
		}
		delay := interval
		if err != nil && claims.Err() == nil {
			w.metrics.DBError("claim")
			w.log.Warn("delivery claim failed")
			delay = w.cfg.PollInterval
		}
		if !wait(claims, jitter(delay)) {
			return
		}
	}
}

func jitter(interval time.Duration) time.Duration {
	return interval - interval/4 + sample(interval/2)
}

func (w *Worker) process(work context.Context, claim store.Claim) bool {
	start := time.Now()
	defer w.metrics.WorkerStarted()()
	ctx, cancel := context.WithTimeout(work, w.cfg.DBTimeout)
	enabled, valid, err := w.queue.Dispatchable(ctx, claim, w.cfg.SendTimeout+w.cfg.DBTimeout+leaseMargin)
	cancel()
	if err != nil {
		if work.Err() == nil {
			w.metrics.DBError("dispatch_check")
			w.log.Warn("delivery dispatch check failed")
		}
		return false
	}
	if !valid || work.Err() != nil {
		return false
	}
	result := store.Result{Outcome: "cancelled", Code: "endpoint_disabled"}
	if enabled {
		ctx, cancel = context.WithTimeout(work, w.cfg.SendTimeout)
		response, sendErr := w.transport.Send(ctx, claim)
		cancel()
		// Let the reaper account for an interrupted send or a claim that
		// lost eligibility between the first check and the signing read.
		if work.Err() != nil || errors.Is(sendErr, store.ErrDispatchUnavailable) {
			return false
		}
		result = attemptResult(claim.Attempt, response, sendErr, sample)
	}
	ctx, cancel = context.WithTimeout(work, w.cfg.DBTimeout)
	defer cancel()
	ok, err := w.queue.Finalize(ctx, claim, result)
	if err != nil && work.Err() == nil {
		w.metrics.DBError("finalize")
		w.log.Warn("delivery finalize failed")
	}
	if err == nil && ok {
		w.metrics.Finalized(result.Outcome, time.Since(start))
		w.log.LogAttrs(work, slog.LevelDebug, "delivery finalized", slog.String("outcome", result.Outcome))
	}
	return err == nil && ok
}

func (w *Worker) reap(parent context.Context) {
	for parent.Err() == nil {
		ctx, cancel := context.WithTimeout(parent, w.cfg.DBTimeout)
		n, err := w.queue.Reap(ctx, w.cfg.ReapBatch, func(attempt int32) time.Duration {
			return RetryDelay(attempt, sample)
		})
		cancel()
		if err != nil && parent.Err() == nil {
			w.metrics.DBError("reap")
			w.log.Warn("delivery reaper failed")
		} else if err == nil {
			w.metrics.Reaped(n)
		}
		if !wait(parent, w.cfg.ReapInterval) {
			return
		}
	}
}

func sample(maximum time.Duration) time.Duration {
	return rand.N(maximum + 1)
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
