// Package httpapi serves the authenticated public API, separate from health probes.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type endpointStore interface {
	Authenticate(context.Context, []byte) (pgtype.UUID, error)
	CreateEndpoint(context.Context, pgtype.UUID, store.Endpoint, store.Secret) (store.Endpoint, error)
	GetEndpoint(context.Context, pgtype.UUID, pgtype.UUID) (store.Endpoint, error)
	DisableEndpoint(context.Context, pgtype.UUID, pgtype.UUID) error
	ListEndpoints(context.Context, pgtype.UUID, *store.Cursor, int32) ([]store.Endpoint, error)
}

type api struct {
	store   endpointStore
	vault   *webhook.Vault
	timeout time.Duration
}

func New(s *store.Store, v *webhook.Vault, timeout time.Duration) http.Handler {
	return (&api{store: s, vault: v, timeout: timeout}).routes()
}

func (a *api) routes() http.Handler {
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { problem(w, 404, "not_found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { problem(w, 405, "method_not_allowed") })
	r.Route("/v1", func(r chi.Router) {
		r.Use(a.authenticate)
		r.Post("/endpoints", a.create)
		r.Get("/endpoints", a.list)
		r.Get("/endpoints/{id}", a.byID)
		r.Delete("/endpoints/{id}", a.byID)
	})
	return r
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

func storeProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		problem(w, 404, "not_found")
	case errors.Is(err, store.ErrLimit):
		problem(w, 429, "endpoint_limit")
	default:
		problem(w, 503, "unavailable")
	}
}
