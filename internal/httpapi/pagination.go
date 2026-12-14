package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
)

// Scope binds cursors to their collection and normalized filters. The empty
// scope preserves the original endpoint-list MAC. The tenant comes from auth.
func (a *api) cursorMAC(tid pgtype.UUID, scope string, position []byte) []byte {
	key := a.vault.CursorKey()
	mac := hmac.New(sha256.New, key[:])
	mac.Write(tid.Bytes[:])
	mac.Write([]byte(scope))
	mac.Write(position)
	return mac.Sum(nil)
}

const positionSize = 8 + 16

func (a *api) signPosition(tid pgtype.UUID, scope string, pos []byte) string {
	return base64.RawURLEncoding.EncodeToString(append(pos, a.cursorMAC(tid, scope, pos)...))
}

func (a *api) verifyPosition(tid pgtype.UUID, scope, s string, n int) []byte {
	size := n + sha256.Size
	enc := base64.RawURLEncoding.Strict()
	if len(s) != enc.EncodedLen(size) {
		return nil
	}
	raw, err := enc.DecodeString(s)
	if err != nil || len(raw) != size || !hmac.Equal(raw[n:], a.cursorMAC(tid, scope, raw[:n])) {
		return nil
	}
	return raw[:n]
}

func (a *api) encodeCursor(tid pgtype.UUID, scope string, created time.Time, id pgtype.UUID) string {
	pos := binary.BigEndian.AppendUint64(nil, uint64(created.UnixMicro()))
	return a.signPosition(tid, scope, append(pos, id.Bytes[:]...))
}

func (a *api) decodeCursor(tid pgtype.UUID, scope, s string) *store.Cursor {
	raw := a.verifyPosition(tid, scope, s, positionSize)
	if raw == nil {
		return nil
	}
	return &store.Cursor{
		CreatedAt: time.UnixMicro(int64(binary.BigEndian.Uint64(raw))).UTC(),
		ID:        pgtype.UUID{Bytes: [16]byte(raw[8:positionSize]), Valid: true},
	}
}

type pageQuery struct {
	limit         int
	cursor, state string
	eventID       pgtype.UUID
}

func parsePage(r *http.Request, deliveries bool) (pageQuery, bool) {
	p := pageQuery{limit: 50}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 {
		return p, false
	}
	for name, values := range query {
		if len(values) != 1 || values[0] == "" {
			return p, false
		}
		switch name {
		case "limit":
			n, err := strconv.ParseUint(values[0], 10, 8)
			if err != nil || n < 1 || n > 100 {
				return p, false
			}
			p.limit = int(n)
		case "cursor":
			p.cursor = values[0]
		case "state":
			if !deliveries {
				return p, false
			}
			switch values[0] {
			case "pending", "retry_wait", "in_flight", "succeeded", "dead", "cancelled":
				p.state = values[0]
			default:
				return p, false
			}
		case "event_id":
			id, ok := canonicalID(values[0])
			if !deliveries || !ok {
				return p, false
			}
			p.eventID = id
		default:
			return p, false
		}
	}
	return p, true
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	p, ok := parsePage(r, false)
	tid := tenant(r)
	before := a.decodeCursor(tid, "", p.cursor)
	if !ok || (p.cursor != "" && before == nil) {
		problem(w, 400, "invalid_query")
		return
	}
	limit := p.limit
	rows, err := a.store.ListEndpoints(r.Context(), tid, before, int32(limit+1))
	if err != nil {
		a.storeProblem(w, err)
		return
	}
	var page struct {
		Items []endpoint `json:"items"`
		Next  *string    `json:"next_cursor"`
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next := a.encodeCursor(tid, "", last.CreatedAt, last.ID)
		page.Next = &next
	}
	page.Items = make([]endpoint, len(rows))
	for i, row := range rows {
		page.Items[i] = metadata(row)
	}
	respond(w, 200, page)
}
