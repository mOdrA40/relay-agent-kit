package httpapi

import (
	"encoding/binary"
	"encoding/json/jsontext"
	"math"
	"net/http"

	"github.com/go-chi/chi/v5"
)

func validKey(key string) bool {
	if len(key) < 1 || len(key) > 128 {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < '!' || key[i] > '~' {
			return false
		}
	}
	return true
}

func idempotencyKey(h http.Header) (string, bool) {
	keys := h.Values("Idempotency-Key")
	if len(keys) != 1 || !validKey(keys[0]) {
		return "", false
	}
	return keys[0], true
}

func (a *api) publish(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(r.Header)
	if !ok {
		problem(w, 400, "invalid_idempotency_key")
		return
	}
	var in struct {
		Type string         `json:"type"`
		Data jsontext.Value `json:"data"`
	}
	raw, ok := readJSON(w, r, &in)
	if !ok {
		return
	}
	if len(in.Type) > 128 || !eventType.MatchString(in.Type) || in.Data.Kind() != jsontext.KindBeginObject {
		problem(w, 400, "invalid_event")
		return
	}
	// Keep data as JSON bytes so large integers never round through float64.
	accepted, err := a.events.Publish(r.Context(), tenant(r), key, in.Type, raw, in.Data)
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	if !accepted.Duplicate {
		a.metrics.Accepted()
	}
	respond(w, 202, accepted)
}

func (a *api) getEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalID(chi.URLParam(r, "id"))
	if !ok || r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, 400, "invalid_request")
		return
	}
	event, err := a.events.GetEvent(r.Context(), tenant(r), id)
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	respond(w, 200, event)
}

func (a *api) getDelivery(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalID(chi.URLParam(r, "id"))
	if !ok || r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, 400, "invalid_request")
		return
	}
	row, err := a.events.GetDelivery(r.Context(), tenant(r), id)
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	respond(w, 200, row)
}

func (a *api) listDeliveries(w http.ResponseWriter, r *http.Request) {
	p, ok := parsePage(r, true)
	tid := tenant(r)
	scope := "deliveries/v1/" + p.state + "/" + p.eventID.String()
	before := a.decodeCursor(tid, scope, p.cursor)
	if !ok || (p.cursor != "" && before == nil) {
		problem(w, 400, "invalid_query")
		return
	}
	rows, err := a.events.ListDeliveries(r.Context(), tid, p.state, p.eventID, before, int32(p.limit+1))
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	var next *string
	if len(rows) > p.limit {
		rows = rows[:p.limit]
		last := rows[p.limit-1]
		cursor := a.encodeCursor(tid, scope, last.CreatedAt, last.ID)
		next = &cursor
	}
	respond(w, 200, map[string]any{"items": rows, "next_cursor": next})
}

func (a *api) listAttempts(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalID(chi.URLParam(r, "id"))
	p, valid := parsePage(r, false)
	if !ok || !valid {
		problem(w, 400, "invalid_request")
		return
	}
	tid := tenant(r)
	scope := "attempts/v1/" + id.String()
	var before int32
	if p.cursor != "" {
		raw := a.verifyPosition(tid, scope, p.cursor, 4)
		if raw == nil || binary.BigEndian.Uint32(raw) == 0 || binary.BigEndian.Uint32(raw) > math.MaxInt32 {
			problem(w, 400, "invalid_cursor")
			return
		}
		before = int32(binary.BigEndian.Uint32(raw))
	}
	rows, err := a.events.ListAttempts(r.Context(), tid, id, before, int32(p.limit+1))
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	var next *string
	if len(rows) > p.limit {
		rows = rows[:p.limit]
		pos := binary.BigEndian.AppendUint32(nil, uint32(rows[p.limit-1].AttemptNo))
		cursor := a.signPosition(tid, scope, pos)
		next = &cursor
	}
	respond(w, 200, map[string]any{"items": rows, "next_cursor": next})
}
