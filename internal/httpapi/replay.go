package httpapi

import (
	"bytes"
	"encoding/json/v2"
	"net/http"

	"github.com/go-chi/chi/v5"
)

func (a *api) replay(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalID(chi.URLParam(r, "id"))
	if !ok || r.URL.RawQuery != "" {
		problem(w, 400, "invalid_request")
		return
	}
	key, ok := idempotencyKey(r.Header)
	if !ok {
		problem(w, 400, "invalid_idempotency_key")
		return
	}

	// A missing body may omit Content-Type. An explicitly supplied media
	// type or encoding still has to match the JSON contract.
	jsonMedia := acceptsJSON(r.Header)
	if !jsonMedia && (len(r.Header.Values("Content-Type")) != 0 || len(r.Header.Values("Content-Encoding")) != 0) {
		problem(w, 415, "unsupported_media_type")
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	if len(body) != 0 {
		if !jsonMedia {
			problem(w, 415, "unsupported_media_type")
			return
		}
		trimmed := bytes.Trim(body, " \t\r\n")
		var empty struct{}
		if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(body, &empty, json.RejectUnknownMembers(true)) != nil {
			problem(w, 400, "invalid_json")
			return
		}
	}

	result, err := a.events.Replay(r.Context(), tenant(r), id, key)
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	respond(w, 202, result)
}
