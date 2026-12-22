// Package httpapi serves the authenticated public API, separate from health probes.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
	"relay.local/relay/internal/webhook"
)

type endpointStore interface {
	Authenticate(context.Context, []byte) (pgtype.UUID, error)
	CreateEndpoint(context.Context, pgtype.UUID, store.Endpoint, store.Secret) (store.Endpoint, error)
	GetEndpoint(context.Context, pgtype.UUID, pgtype.UUID) (store.Endpoint, error)
	DisableEndpoint(context.Context, pgtype.UUID, pgtype.UUID) error
	ListEndpoints(context.Context, pgtype.UUID, *store.Cursor, int32) ([]store.Endpoint, error)
}

type eventStore interface {
	Publish(context.Context, pgtype.UUID, string, string, []byte, []byte) (store.AcceptedEvent, error)
	GetEvent(context.Context, pgtype.UUID, pgtype.UUID) (store.Event, error)
	GetDelivery(context.Context, pgtype.UUID, pgtype.UUID) (store.Delivery, error)
	ListDeliveries(context.Context, pgtype.UUID, string, pgtype.UUID, *store.Cursor, int32) ([]store.Delivery, error)
	ListAttempts(context.Context, pgtype.UUID, pgtype.UUID, int32, int32) ([]store.Attempt, error)
	Replay(context.Context, pgtype.UUID, pgtype.UUID, string) (store.ReplayAccepted, error)
}

type api struct {
	managed bool
	store   endpointStore
	events  eventStore
	vault   *webhook.Vault
	timeout time.Duration
	metrics *telemetry.Metrics
	logger  *slog.Logger
}

func New(s *store.Store, v *webhook.Vault, timeout time.Duration) http.Handler {
	return NewWithTelemetry(s, v, timeout, nil, nil)
}

func NewWithTelemetry(s *store.Store, v *webhook.Vault, timeout time.Duration, m *telemetry.Metrics, logger *slog.Logger) http.Handler {
	return (&api{store: s, events: s, vault: v, timeout: timeout, metrics: m, logger: logger, managed: managedEndpoints}).routes()
}

func (a *api) routes() http.Handler {
	r := chi.NewRouter()
	if a.metrics != nil || a.logger != nil {
		r.Use(a.observe)
	}
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { problem(w, 404, "not_found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { problem(w, 405, "method_not_allowed") })
	r.Route("/v1", func(r chi.Router) {
		r.Use(a.authenticate)
		if !a.managed {
			r.Post("/endpoints", a.create)
			r.Delete("/endpoints/{id}", a.byID)
		}
		r.Get("/endpoints", a.list)
		r.Get("/endpoints/{id}", a.byID)
		r.Post("/events", a.publish)
		r.Get("/events/{id}", a.getEvent)
		r.Get("/deliveries", a.listDeliveries)
		r.Get("/deliveries/{id}", a.getDelivery)
		r.Get("/deliveries/{id}/attempts", a.listAttempts)
		r.Post("/deliveries/{id}/replay", a.replay)
	})
	return r
}

func (a *api) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(wrapped, r)
		route := telemetry.SafeRoute(chi.RouteContext(r.Context()).RoutePattern())
		method := telemetry.SafeMethod(r.Method)
		status := wrapped.Status()
		if status == 0 {
			status = http.StatusOK
		}
		elapsed := time.Since(start)
		a.metrics.HTTP(route, method, status, elapsed)
		if a.logger != nil {
			a.logger.LogAttrs(r.Context(), slog.LevelInfo, "API request",
				slog.String("route", route), slog.String("method", method),
				slog.Int("status", status), slog.Duration("duration", elapsed))
		}
	})
}

type tenantKey struct{}

func tenant(r *http.Request) pgtype.UUID {
	return r.Context().Value(tenantKey{}).(pgtype.UUID)
}

func (a *api) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), a.timeout)
		defer cancel()
		digest, err := auth.Bearer(r.Header)
		if err != nil {
			problem(w, 401, "unauthorized")
			return
		}
		id, err := a.store.Authenticate(ctx, digest)
		if errors.Is(err, store.ErrNotFound) {
			problem(w, 401, "unauthorized")
			return
		}
		if err != nil || !id.Valid {
			a.metrics.DBError("authenticate")
			problem(w, 503, "unavailable")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, tenantKey{}, id)))
	})
}

func newUUID() pgtype.UUID {
	u := pgtype.UUID{Valid: true}
	_, _ = rand.Read(u.Bytes[:])
	u.Bytes[6] = u.Bytes[6]&0x0f | 0x40
	u.Bytes[8] = u.Bytes[8]&0x3f | 0x80
	return u
}

func canonicalID(raw string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if id.Scan(raw) != nil || !id.Valid || id.String() != raw {
		return pgtype.UUID{}, false
	}
	return id, true
}

// Return the exact body for hashing, including whitespace. JSON v2 rejects
// invalid UTF-8, duplicate names, unknown envelope fields and trailing data.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) ([]byte, bool) {
	if r.URL.RawQuery != "" {
		problem(w, 400, "invalid_query")
		return nil, false
	}
	if !acceptsJSON(r.Header) {
		problem(w, 415, "unsupported_media_type")
		return nil, false
	}
	body, ok := readBody(w, r)
	if !ok {
		return nil, false
	}
	if json.Unmarshal(body, dst, json.RejectUnknownMembers(true)) != nil {
		problem(w, 400, "invalid_json")
		return nil, false
	}
	return body, true
}

func acceptsJSON(headers http.Header) bool {
	media, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	return err == nil && media == "application/json" && len(headers.Values("Content-Type")) == 1 &&
		(params["charset"] == "" || strings.EqualFold(params["charset"], "utf-8")) &&
		len(headers.Values("Content-Encoding")) == 0
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem(w, 413, "payload_too_large")
		return nil, false
	}
	if err != nil {
		problem(w, 400, "invalid_json")
		return nil, false
	}
	return body, true
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/problem+json")
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, map[string]any{
		"type": "about:blank", "title": http.StatusText(status), "status": status,
		"code": code, "request_id": newUUID().String(),
	})
}

func respond(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		problem(w, 500, "internal_error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (a *api) storeProblem(w http.ResponseWriter, err error) {
	var quota *store.QuotaError
	switch {
	case errors.Is(err, store.ErrNotFound):
		problem(w, 404, "not_found")
	case errors.Is(err, store.ErrConflict):
		problem(w, 409, "idempotency_conflict")
	case errors.Is(err, store.ErrReplayConflict):
		problem(w, 409, "replay_conflict")
	case errors.Is(err, store.ErrLimit):
		problem(w, 429, "endpoint_limit")
	case errors.As(err, &quota):
		code := "admission_limit"
		switch quota.Code {
		case "event_rate_limit":
			code = quota.Code
			if quota.RetryAfter > 0 {
				seconds := int64(quota.RetryAfter / time.Second)
				if quota.RetryAfter%time.Second != 0 {
					seconds++
				}
				w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
			}
		case "active_delivery_limit":
			code = quota.Code
		}
		problem(w, 429, code)
	default:
		a.metrics.DBError("api_store")
		problem(w, 503, "unavailable")
	}
}
