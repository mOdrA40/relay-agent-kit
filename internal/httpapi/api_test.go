package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

const validBody = `{"url":"https://hooks.relay-demo.com/path?key=private","event_types":["Order.created","order.created"]}`

// This spy checks the HTTP boundary only. PostgreSQL integration covers persistence.
type spy struct {
	t                     *testing.T
	tenant                pgtype.UUID
	token                 string
	digest                []byte
	authErr, errorOnWrite error
	created               store.Endpoint
	secret                store.Secret
	rows                  []store.Endpoint
	before                *store.Cursor
	limit                 int32
}

func (s *spy) Authenticate(ctx context.Context, digest []byte) (pgtype.UUID, error) {
	if _, ok := ctx.Deadline(); !ok || !bytes.Equal(digest, s.digest) {
		s.t.Fatal("missing deadline or incorrect credential digest")
	}
	return s.tenant, s.authErr
}

func (s *spy) CreateEndpoint(_ context.Context, tid pgtype.UUID, ep store.Endpoint, secret store.Secret) (store.Endpoint, error) {
	if tid != s.tenant {
		s.t.Fatal("tenant mismatch")
	}
	ep.CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("test", 3600))
	s.created, s.secret = ep, secret
	return ep, s.errorOnWrite
}

func (s *spy) GetEndpoint(_ context.Context, tid, id pgtype.UUID) (store.Endpoint, error) {
	if tid != s.tenant || id != s.created.ID {
		return store.Endpoint{}, store.ErrNotFound
	}
	return s.created, nil
}

func (s *spy) DisableEndpoint(ctx context.Context, tid, id pgtype.UUID) error {
	if _, err := s.GetEndpoint(ctx, tid, id); err != nil {
		return err
	}
	s.created.Enabled = false
	return nil
}

func (s *spy) ListEndpoints(_ context.Context, tid pgtype.UUID, before *store.Cursor, limit int32) ([]store.Endpoint, error) {
	if tid != s.tenant {
		s.t.Fatal("tenant mismatch")
	}
	s.before, s.limit = before, limit
	return s.rows, nil
}

func setup(t *testing.T) (*spy, *api, http.Handler) {
	t.Helper()
	token, digest := auth.NewKey()
	s := &spy{t: t, tenant: newUUID(), token: token, digest: digest}
	v, err := webhook.NewVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "test")
	if err != nil {
		t.Fatal(err)
	}
	a := &api{store: s, vault: v, timeout: time.Second}
	return s, a, a.routes()
}

func (s *spy) request(h http.Handler, method, path, body string, want int, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+s.token)
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("X-Tenant-ID", newUUID().String())
	r.Header.Set("X-Request-ID", "untrusted")
	for _, fn := range mutate {
		fn(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%s: status=%d want=%d or missing cache control", method, w.Code, want)
	}
	if want >= 400 {
		var p struct {
			Type   string `json:"type"`
			Code   string `json:"code"`
			Title  string `json:"title"`
			Status int    `json:"status"`
			ID     string `json:"request_id"`
		}
		var id pgtype.UUID
		if w.Header().Get("Content-Type") != "application/problem+json" || json.Unmarshal(w.Body.Bytes(), &p, json.RejectUnknownMembers(true)) != nil ||
			p.Type == "" || p.Title == "" || p.Code == "" || p.Status != want || id.Scan(p.ID) != nil ||
			strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), s.token) || strings.Contains(w.Body.String(), "whsec_") {
			s.t.Fatal("invalid or unredacted problem response")
		}
	}
	return w
}

func TestEndpointLifecycle(t *testing.T) {
	s, a, h := setup(t)
	body := validBody + strings.Repeat(" ", (256<<10)-len(validBody))
	w := s.request(h, "POST", "/v1/endpoints", body, 201)
	var out endpoint
	if err := json.Unmarshal(w.Body.Bytes(), &out, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal("invalid response")
	}
	ep := s.created
	if !ep.ID.Valid || out.ID != ep.ID.String() || !out.Enabled || out.URL != ep.URL || len(out.EventTypes) != 2 ||
		!strings.Contains(w.Body.String(), "2026-01-02T02:04:05Z") || s.secret.MasterKeyID != "test" || s.secret.Version != 1 {
		t.Fatal("unexpected stored or returned metadata")
	}
	raw, err := a.vault.Open(s.tenant, ep.ID, 1, s.secret.Nonce, s.secret.Ciphertext)
	if err != nil || out.SigningSecret != "whsec_"+base64.StdEncoding.EncodeToString(raw) {
		t.Fatal("secret mismatch")
	}
	path := "/v1/endpoints/" + out.ID
	for _, enabled := range []bool{true, false} {
		w = s.request(h, "GET", path, "", 200)
		if strings.Contains(w.Body.String(), "signing_secret") || !strings.Contains(w.Body.String(), `"enabled":`+strconv.FormatBool(enabled)) {
			t.Fatal("invalid metadata or secret disclosed")
		}
		if s.request(h, "DELETE", path, "", 204).Body.Len() != 0 {
			t.Fatal("unexpected response body")
		}
	}
}

func TestInvalidCreate(t *testing.T) {
	s, _, h := setup(t)
	for _, body := range []string{"", "null", "{}", "[]", validBody + "{}", validBody + "x",
		strings.Replace(validBody, "https:", "http:", 1),
		strings.Replace(validBody, `"url"`, `"URL"`, 1),
		strings.Replace(validBody, "{", `{"tenant_id":"ignored",`, 1),
		strings.Replace(validBody, "{", `{"url":"https://hooks.relay-demo.com",`, 1),
		strings.Replace(validBody, "Order.created", "order.created", 1),
		strings.Replace(validBody, "Order.created", "Order.*", 1),
		strings.Replace(validBody, "Order.created", "Order..created", 1),
		strings.Replace(validBody, "Order.created", strings.Repeat("x", 129), 1),
		strings.Replace(validBody, "Order.created", "\xff", 1),
	} {
		s.request(h, "POST", "/v1/endpoints", body, 400)
	}
	s.request(h, "POST", "/v1/endpoints", strings.Repeat(" ", (256<<10)+1), 413)
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Content-Type") },
		func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		func(r *http.Request) { r.Header.Add("Content-Type", "application/json") },
		func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") },
	} {
		s.request(h, "POST", "/v1/endpoints", validBody, 415, mutate)
	}
	if s.created.ID.Valid {
		t.Fatal("stored invalid input")
	}
	events := []string{strings.Repeat("x", 128)}
	for i := 1; i < 50; i++ {
		events = append(events, strconv.Itoa(i))
	}
	if validSubscriptions(nil) || !validSubscriptions(events) || validSubscriptions(append(events, "last")) {
		t.Fatal("invalid subscription bounds")
	}
}

func TestProblems(t *testing.T) {
	s, _, h := setup(t)
	s.request(h, "GET", "/v1/endpoints", "", 401, func(r *http.Request) { r.Header.Del("Authorization") })
	s.authErr = store.ErrNotFound
	s.request(h, "GET", "/v1/endpoints", "", 401)
	s.authErr = errors.New("private")
	s.request(h, "GET", "/v1/endpoints", "", 503)
	s.authErr = nil
	s.request(h, "GET", "/v1/endpoints/bad", "", 400)
	s.request(h, "GET", "/v1/endpoints/AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA", "", 400)
	for _, method := range []string{"GET", "DELETE"} {
		s.request(h, method, "/v1/endpoints/"+newUUID().String(), "", 404)
	}
	s.request(h, "PATCH", "/v1/endpoints/"+newUUID().String(), "", 405)
	s.request(h, "POST", "/v1/deliveries/"+newUUID().String()+"/replay", "", 400)
	s.request(h, "GET", "/healthz", "", 404)
	s.errorOnWrite = store.ErrLimit
	s.request(h, "POST", "/v1/endpoints", validBody, 429)
	s.errorOnWrite = errors.New("private")
	s.request(h, "POST", "/v1/endpoints", validBody, 503)
}

func TestPagination(t *testing.T) {
	s, _, h := setup(t)
	w := s.request(h, "GET", "/v1/endpoints", "", 200)
	if s.limit != 51 || s.before != nil || !strings.Contains(w.Body.String(), `"items":[]`) || !strings.Contains(w.Body.String(), `"next_cursor":null`) {
		t.Fatal("invalid empty page")
	}
	first := store.Endpoint{ID: newUUID(), CreatedAt: time.UnixMicro(123456789)}
	s.rows = []store.Endpoint{first, {ID: newUUID()}}
	w = s.request(h, "GET", "/v1/endpoints?limit=1", "", 200)
	var page struct {
		Items []endpoint `json:"items"`
		Next  string     `json:"next_cursor"`
	}
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Next == "" || strings.Contains(w.Body.String(), "signing_secret") || s.limit != 2 {
		t.Fatal("invalid first page")
	}
	s.request(h, "GET", "/v1/endpoints?limit=100&cursor="+page.Next, "", 200)
	if s.before == nil || s.before.ID != first.ID || !s.before.CreatedAt.Equal(first.CreatedAt) || s.limit != 101 {
		t.Fatal("wrong keyset position")
	}
	// The timestamp starts with a zero byte. Change it while preserving valid base64.
	tampered := "B" + page.Next[1:]
	for _, query := range []string{"limit=0", "limit=101", "limit=a", "limit=1&limit=2", "tenant_id=x", "cursor=", "cursor=%xx", "cursor=" + tampered} {
		s.request(h, "GET", "/v1/endpoints?"+query, "", 400)
	}
	s.tenant = newUUID()
	s.request(h, "GET", "/v1/endpoints?cursor="+page.Next, "", 400)
}
