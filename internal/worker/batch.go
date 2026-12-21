package worker

import (
	"context"
	"errors"
	"time"

	"relay.local/relay/internal/store"
)

type successFinalizer interface {
	FinalizeSuccesses(context.Context, []store.Claim, []int32) ([]bool, error)
}

type batchQueue struct {
	queue
	requests chan<- successRequest
}

type successRequest struct {
	ctx    context.Context
	claim  store.Claim
	status int32
	reply  chan commitResult
}

type commitResult struct {
	applied bool
	err     error
}

func (q *batchQueue) Finalize(ctx context.Context, claim store.Claim, result store.Result) (bool, error) {
	if result.Outcome != "success" {
		return q.queue.Finalize(ctx, claim, result)
	}
	request := successRequest{ctx: ctx, claim: claim, status: result.HTTPStatus, reply: make(chan commitResult, 1)}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case q.requests <- request:
		// Once accepted, the slot belongs to the writer until commit or rollback.
		outcome := <-request.reply
		return outcome.applied, outcome.err
	}
}

func writeSuccesses(writer successFinalizer, requests <-chan successRequest, limit int) {
	claims := make([]store.Claim, limit)
	statuses := make([]int32, limit)
	replies := make([]chan commitResult, limit)
	for first := range requests {
		// All slots use the same DB timeout. Include collection time in the
		// first slot's deadline and propagate cancellation on forced drain.
		claims[0], statuses[0], replies[0] = first.claim, first.status, first.reply
		n := 1
		timer := time.NewTimer(2 * time.Millisecond)
	collect:
		for n < limit {
			select {
			case r := <-requests:
				claims[n], statuses[n], replies[n] = r.claim, r.status, r.reply
				n++
			case <-timer.C:
				break collect
			case <-first.ctx.Done():
				break collect
			}
		}
		timer.Stop()
		applied, err := writer.FinalizeSuccesses(first.ctx, claims[:n], statuses[:n])
		if err == nil && len(applied) != n {
			err = errors.New("unexpected success batch result count")
		}
		for i, reply := range replies[:n] {
			reply <- commitResult{applied: err == nil && applied[i], err: err}
		}
		clear(claims[:n])
		clear(replies[:n])
	}
}
