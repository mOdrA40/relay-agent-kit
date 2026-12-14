# HTTP API v1

OpenAPI file defines paths and response shapes. This document defines behavioral semantics. All `/v1` calls require `Authorization: Bearer rlk_...`; tenant from token only. No tenant header. JSON request Content-Type `application/json`; errors `application/problem+json` with type, title, status, code, request_id; no raw internal details. UUIDs canonical lowercase, UTC RFC3339 timestamps. All write responses `Cache-Control: no-store`.

| Method | Path | Behavior |
|---|---|---|
| POST | /v1/endpoints | 201, URL + exact subscription types, secret returned once |
| GET | /v1/endpoints | 200, tenant-scoped cursor pagination |
| GET | /v1/endpoints/{id} | 200, metadata, never secret |
| DELETE | /v1/endpoints/{id} | 204, soft disable, idempotent; never physically delete |
| POST | /v1/events | 202, required Idempotency-Key, atomic event + delivery rows |
| GET | /v1/events/{id} | 200, metadata and initial delivery count, no payload |
| GET | /v1/deliveries | 200, optional state and event_id filters |
| GET | /v1/deliveries/{id} | 200, delivery metadata |
| GET | /v1/deliveries/{id}/attempts | 200, paginated attempt metadata |
| POST | /v1/deliveries/{id}/replay | 202, required Idempotency-Key, latest dead generation only |
| GET | /healthz | 200 if alive (no DB probe) |
| GET | /readyz | 200 if ready, 503 otherwise (DB/migration checks); private |
| GET | /metrics | Prometheus scrape; private listener/network |

Endpoint creation body: `{"url":"https://hooks.relay-demo.com/hooks","event_types":["order.created"]}`. Exact types only, max 50 unique per endpoint. No arbitrary headers, no patch URL. Example endpoint response: `{"id":"...","url":"https://hooks.relay-demo.com/hooks","event_types":["order.created"],"enabled":true,"created_at":"...","signing_secret":"whsec_..."}`; omit signing_secret except creation. Rotation via admin CLI; no API secret retrieval.

Event publish body: `{"type":"order.created","data":{"order_id":"ord_123"}}`. Type matches `^[a-zA-Z0-9_]+(\.[a-zA-Z0-9_]+)*$`, max 128 chars; data is JSON object. Reject unknown top-level fields and invalid JSON/trailing bytes. Maximum complete request 256KiB. Idempotency-Key 1–128 printable non-space ASCII chars; scope tenant/publish or tenant/source delivery/replay. Store SHA-256 of exact raw event request; identical key + identical bytes returns same 202 ID/count, different bytes 409. Reuse identical bytes on retry, including whitespace. Envelope generated once with `type`, `timestamp` (server acceptance time), `data`; persist serialized bytes and send exact same body each attempt. Response `{"event_id":"...","delivery_count":2}`. No subscriber is valid with count 0.

Replay requires empty body or `{}` only (reject other fields); key scope as above; response `{"delivery_id":"...","event_id":"...","generation":1}`. Identical replay key returns original result even after generation changes; new key on no-longer-latest source returns 409. Replay preserves webhook ID (receiver might deduplicate); a new business action requires a new event. No replay of succeeded/cancelled/in-flight. Disabled endpoint => 409.

Use `GET /v1/deliveries?state=dead` to page through dead deliveries. New events and replays share the tenant's admission counter, including events with zero subscribers. A matching idempotent retry bypasses admission. The codes `event_rate_limit` and `active_delivery_limit` distinguish the two 429 responses. The minute quota includes `Retry-After` rounded up to a whole second. The active delivery quota has no fixed reset time.

List shape `{ "items": [...], "next_cursor": "opaque-or-null" }`; default 50, max 100. Keyset order created_at DESC, id DESC; attempt list uses attempt_no DESC. Validate cursor and bind it to filter context; never trust cursor as tenant authority. Invalid cursor/filter => 400.

Status: 400 invalid input, 401 invalid/revoked/missing token, 404 absent or foreign ID, 409 idempotency/state conflict, 413 payload too large, 415 media type, 429 quotas (Retry-After when meaningful), 503 temporary DB/unready (retry same idempotency key), 500 unexpected server error. Endpoint max limit uses 429. No raw upstream bodies exposed. Request IDs generated server-side. No success response until commit.
