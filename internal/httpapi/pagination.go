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

// The key is specific to endpoint lists. Authenticate the server-derived
// tenant alongside the timestamp and UUID, without embedding it in the URL.
func (a *api) cursorMAC(tid pgtype.UUID, position []byte) []byte {
	key := a.vault.CursorKey()
	mac := hmac.New(sha256.New, key[:])
	mac.Write(tid.Bytes[:])
	mac.Write(position)
	return mac.Sum(nil)
}

const positionSize = 8 + 16

func (a *api) encodeCursor(tid pgtype.UUID, ep store.Endpoint) string {
	pos := binary.BigEndian.AppendUint64(nil, uint64(ep.CreatedAt.UnixMicro()))
	pos = append(pos, ep.ID.Bytes[:]...)
	return base64.RawURLEncoding.EncodeToString(append(pos, a.cursorMAC(tid, pos)...))
}

func (a *api) decodeCursor(tid pgtype.UUID, s string) *store.Cursor {
	const size = positionSize + sha256.Size
	enc := base64.RawURLEncoding.Strict()
	if len(s) != enc.EncodedLen(size) {
		return nil
	}
	raw, err := enc.DecodeString(s)
	if err != nil || len(raw) != size || !hmac.Equal(raw[positionSize:], a.cursorMAC(tid, raw[:positionSize])) {
		return nil
	}
	return &store.Cursor{
		CreatedAt: time.UnixMicro(int64(binary.BigEndian.Uint64(raw))).UTC(),
		ID:        pgtype.UUID{Bytes: [16]byte(raw[8:positionSize]), Valid: true},
	}
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 {
		problem(w, 400, "invalid_request")
		return
	}
	limit := 50
	tid := tenant(r)
	var before *store.Cursor
	for name, values := range query {
		if len(values) != 1 || (name != "limit" && name != "cursor") {
			problem(w, 400, "invalid_query")
			return
		}
		if name == "limit" {
			n, err := strconv.ParseUint(values[0], 10, 8)
			if err != nil || n < 1 || n > 100 {
				problem(w, 400, "invalid_limit")
				return
			}
			limit = int(n)
		} else {
			before = a.decodeCursor(tid, values[0])
			if before == nil {
				problem(w, 400, "invalid_cursor")
				return
			}
		}
	}
	rows, err := a.store.ListEndpoints(r.Context(), tid, before, int32(limit+1))
	if err != nil {
		storeProblem(w, err)
		return
	}
	var page struct {
		Items []endpoint `json:"items"`
		Next  *string    `json:"next_cursor"`
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next := a.encodeCursor(tid, rows[limit-1])
		page.Next = &next
	}
	page.Items = make([]endpoint, len(rows))
	for i, row := range rows {
		page.Items[i] = metadata(row)
	}
	respond(w, 200, page)
}
