package worker

import (
	"errors"
	"net/http"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

// RetryDelay implements full jitter for a one-based failed attempt. sample
// returns a duration between zero and its argument, inclusive.
func RetryDelay(attempt int32, sample func(time.Duration) time.Duration) time.Duration {
	const capDelay = time.Hour
	limit := 5 * time.Second
	for n := int32(1); n < attempt && limit < capDelay; n++ {
		limit = min(limit*2, capDelay)
	}
	return min(max(sample(limit), time.Second), limit)
}

// attemptResult combines jitter and the receiver's minimum. Finalization applies
// the delay using PostgreSQL time and stops if the delivery budget has expired.
func attemptResult(attempt int32, response webhook.Response, err error, draw func(time.Duration) time.Duration) store.Result {
	result := classify(response.Status, err)
	if result.Outcome == "retryable" {
		result.Delay = RetryDelay(attempt, draw)
		if err == nil && (response.Status == http.StatusTooManyRequests || response.Status == http.StatusServiceUnavailable) {
			result.Delay = max(result.Delay, min(response.RetryAfter, 24*time.Hour))
		}
	}
	return result
}

// classify bounds the public audit fields independently of transport errors.
func classify(status int, err error) store.Result {
	switch {
	case errors.Is(err, webhook.ErrDestination):
		return store.Result{Outcome: "permanent", Code: "destination_policy"}
	case errors.Is(err, errSigningKey):
		return store.Result{Outcome: "retryable", Code: "signing_key_unavailable"}
	case err != nil:
		return store.Result{Outcome: "retryable", Code: "transport_error"}
	case status >= 200 && status < 300:
		return store.Result{Outcome: "success", HTTPStatus: int32(status)}
	case status == 408 || status == 425 || status == 429 ||
		(status >= 500 && status <= 599 && status != 501 && status != 505):
		return store.Result{Outcome: "retryable", Code: "http_retryable", HTTPStatus: int32(status)}
	case status >= 300 && status <= 599:
		return store.Result{Outcome: "permanent", Code: "http_permanent", HTTPStatus: int32(status)}
	default:
		return store.Result{Outcome: "retryable", Code: "invalid_response"}
	}
}
