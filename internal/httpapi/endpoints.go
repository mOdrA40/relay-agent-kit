package httpapi

import (
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type endpoint struct {
	ID            string    `json:"id"`
	URL           string    `json:"url"`
	EventTypes    []string  `json:"event_types"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
	SigningSecret string    `json:"signing_secret,omitempty"`
}

func metadata(ep store.Endpoint) endpoint {
	return endpoint{ID: ep.ID.String(), URL: ep.URL, EventTypes: ep.EventTypes, Enabled: ep.Enabled, CreatedAt: ep.CreatedAt.UTC()}
}

var eventType = regexp.MustCompile(`^[a-zA-Z0-9_]+(\.[a-zA-Z0-9_]+)*$`)

func validSubscriptions(types []string) bool {
	if len(types) < 1 || len(types) > 50 {
		return false
	}
	seen := make(map[string]bool, len(types))
	for _, typ := range types {
		if len(typ) > 128 || !eventType.MatchString(typ) || seen[typ] {
			return false
		}
		seen[typ] = true
	}
	return true
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		problem(w, 400, "invalid_query")
		return
	}
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 ||
		(params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) || len(r.Header.Values("Content-Encoding")) != 0 {
		problem(w, 415, "unsupported_media_type")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem(w, 413, "payload_too_large")
		return
	}
	var in struct {
		URL        string   `json:"url"`
		EventTypes []string `json:"event_types"`
	}
	// JSON v2 rejects duplicate names, invalid UTF-8 and trailing documents.
	if err != nil || json.Unmarshal(body, &in, json.RejectUnknownMembers(true)) != nil ||
		!validSubscriptions(in.EventTypes) || webhook.ValidateURL(in.URL) != nil {
		problem(w, 400, "invalid_endpoint")
		return
	}
	id := newUUID()
	tid := tenant(r)
	const version = 1
	wire, nonce, ciphertext := a.vault.Generate(tid, id, version)
	ep, err := a.store.CreateEndpoint(r.Context(), tid,
		store.Endpoint{ID: id, URL: in.URL, EventTypes: in.EventTypes, Enabled: true},
		store.Secret{Version: version, MasterKeyID: a.vault.KeyID(), Nonce: nonce, Ciphertext: ciphertext})
	if err != nil {
		storeProblem(w, err)
		return
	}
	out := metadata(ep)
	out.SigningSecret = wire
	respond(w, 201, out)
}

func (a *api) byID(w http.ResponseWriter, r *http.Request) {
	raw := chi.URLParam(r, "id")
	var id pgtype.UUID
	if r.URL.RawQuery != "" || r.ContentLength != 0 || id.Scan(raw) != nil || id.String() != raw {
		problem(w, 400, "invalid_request")
		return
	}
	if r.Method == http.MethodDelete {
		if err := a.store.DisableEndpoint(r.Context(), tenant(r), id); err != nil {
			storeProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ep, err := a.store.GetEndpoint(r.Context(), tenant(r), id)
	if err != nil {
		storeProblem(w, err)
		return
	}
	respond(w, 200, metadata(ep))
}
