# Code rules

One way to write code across the whole project. If a rule doesn't fit a case, ask and update this file.

## 1. Folder structure

```
cmd/
  api/main.go             # wires config, db, modules, routes
  worker/main.go          # wires consumers, outbox relay, scheduler
  migrate/main.go
api/openapi.yaml          # contract (edit by hand); api/openapi.d.ts = generated TS types for the FE
internal/
  platform/               # shared, no business logic
    config/  db/  httpx/  middleware/  apperr/  events/  mq/  crypto/  storage/  clock/  logger/  health/
    testinfra/            # testcontainers helpers, integration tests only
    apispec/  apidocs/    # contract loader + 501 for unbuilt operations; Swagger UI /docs
  gen/apitypes/           # generated Go types from api/openapi.yaml (`task gen`, never edit)
  modules/
    <module>/             # e.g. viewing
      controller.go       # HTTP only
      service.go          # business rules
      repository.go       # DB access (GORM)
      model.go            # GORM structs (tables)
      dto.go              # request / response structs
      enum.go             # typed enums
      events.go           # event types + payload structs this module publishes
      consumers.go        # RabbitMQ handlers this module owns
      routes.go           # Register(r chi.Router, deps)
      *_test.go
  integrations/
    <provider>/ port.go  mock/  live/
db/migrations/            # goose SQL: 20261201120000_create_listings.sql
db/seed/
bruno/                    # Bruno collection: one folder per module + environments/local.bru
```

- **Package names:** lowercase, single word, no underscores (`viewing`, `httpx`).
- **File names:** `snake_case.go`; tests next to the file (`service_test.go`).

## 2. Layers

```
HTTP → middleware → controller → service → repository → DB
                                  ↓
                           integrations (via interface)
```

| Layer | Does | Never |
| --- | --- | --- |
| **controller** | bind request → validate DTO → call service → write envelope | business rules, DB, GORM |
| **service** | business rules, permissions/ownership, transactions, outbox messages | HTTP types, GORM queries, publishing to RabbitMQ directly |
| **repository** | GORM queries for **its own module's tables** | business rules, other modules' tables |
| **model** | GORM structs = tables | JSON tags for the API |
| **dto** | request/response shapes (match FE DTOs) | GORM tags |

- **Depend on interfaces**, declared by the consumer (the service declares the repository interface it needs).
- **Constructors:** `NewService(repo Repository, clock clock.Clock, …) *Service`. Wiring is manual in `cmd/*/main.go`, no DI framework.
- **Cross-module:** call the other module's **service interface**, or react to its **event**. Never import another module's repository or model.

```go
// controller.go
// Create handles POST /me/threads/:id/viewings.
func (c *Controller) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateViewingRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	v, err := c.svc.Request(r.Context(), auth.UserID(r), chi.URLParam(r, "id"), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, r, toViewingDTO(v))
}
```

## 3. Database and ORM

- **GORM** for data access; **goose SQL files** for schema. Never `AutoMigrate`.
- Always `db.WithContext(ctx)`.
- Lists: select only needed columns, always paginate, avoid N+1 (`Preload` only what the DTO needs).
- Complex search and PostGIS queries: `Raw`/`Exec` with bound params inside the repository. Never build SQL with string concatenation.
- **Transactions are owned by the service** through `db.TxManager`:

```go
// Request creates a viewing request, its viewing.requested event and the 24 h expiry job in one transaction.
func (s *Service) Request(ctx context.Context, buyerID, threadID string, in CreateViewingRequest) (*Viewing, error) {
	var out *Viewing
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		// … check slot, insert, s.outbox.Event(ctx, ViewingRequested{…}), s.outbox.Delayed(ctx, ExpireViewing{…}, 24*time.Hour)
		return nil
	})
	return out, err
}
```

- **Tables:** plural `snake_case`; columns `snake_case`; every table has `id uuid`, `created_at`, `updated_at`; soft delete only where retention needs it (`deleted_at`).
- **IDs:** UUIDv7 generated in Go.
- **Money:** `int64` satang. **Time:** `time.Time` in UTC, `timestamptz`.

## 4. Enums

Typed string + constants + `Valid()`; the DB enforces it with a `CHECK` constraint (easier to change than Postgres enum types).

```go
// ListingStatus is the lifecycle state of a listing.
type ListingStatus string

const (
	ListingDraft         ListingStatus = "draft"
	ListingPendingReview ListingStatus = "pending_review"
	ListingPublished     ListingStatus = "published"
	ListingRejected      ListingStatus = "rejected"
	ListingExpired       ListingStatus = "expired"
	ListingClosed        ListingStatus = "closed"
)

func (s ListingStatus) Valid() bool { … }
```

- Enum values are the same strings as the FE types.
- State changes go through one service method per transition (`Approve`, `Reject`), never a raw `status` update.

## 5. Validation

| Where | What |
| --- | --- |
| Controller | shape and format: `validate:"required,max=80"` tags on DTOs (`go-playground/validator`) |
| Service | business rules: slot free, quota, KYC approved, ownership, state transition allowed |

- Validation errors return `422 validation_failed` with `fields` (Thai messages, keys = JSON field names).

## 6. Errors

- Use `apperr` everywhere:

```go
return apperr.NotFound("listing")                   // 404 not_found
return apperr.Conflict("slot_taken", "เวลานี้มีคนจองแล้ว") // 409
return apperr.Validation(map[string]string{"price": "ราคาต้องมากกว่า 0"})
return fmt.Errorf("load thread %s: %w", id, err)     // wrap unknown errors with context
```

- **One place maps errors to HTTP:** `httpx.Error`. Unknown errors → `500 internal`, logged once with `requestId`; internal details never reach the client.
- Repositories translate `gorm.ErrRecordNotFound` to `apperr.NotFound`.
- No `panic` outside startup. The `recover` middleware is only a safety net.

## 7. Responses

- Only through `httpx`: `OK`, `Created`, `Accepted`, `List(w, r, items, pagination)`, `Error`.
- Always the envelope `{ success, data, error, meta }` (see `API_SPEC.md` §1).
- `meta.mock` is set automatically: a mock adapter calls `integrations.MarkMock(ctx)`, and `httpx` reads it.

## 8. Middleware (order)

1. `RequestID` (read/set `X-Request-Id`)
2. `Logger` + OpenTelemetry tracing (outside `Recover`, so a recovered panic is logged as a 500)
3. `Recover`
4. `CORS` (web + admin origins from env)
5. `BodyLimit` (413 `payload_too_large`)
6. `MockTracking` (lets mock adapters set `meta.mock`)
7. `RateLimit` (Redis)
8. `Session` (loads user from cookie)
9. `CSRF` (writes only)
10. `RequireAuth` / `RequireRole(...)` per route group

1–6 are in `internal/platform/middleware` (BE-04); 7–10 come with identity (BE-10).
`/healthz` and `/readyz` go through the chain but log at DEBUG.

## 9. Config and env

- **Nothing hard-coded** that can change between environments: URLs, ports, secrets, timeouts, limits, feature flags, CORS origins, provider modes.
- All config in one struct loaded by `config.Load()` (`caarlos0/env`); required values fail fast at startup.
- Business values that admins change (prices, slots per day, quotas) live in the **database** (`price_book`, settings), not env.
- Every new variable goes into `.env.example` with a safe local default and a one-line comment.

## 10. Comments

- **One line above every exported function and important unexported one**, starting with the name: `// Approve publishes a listing and starts its paid promotion.`
- A **short block** only for non-obvious logic (business rule, edge case, why not how).
- No commented-out code. `TODO(#issue): …` only with an issue number.

## 11. Logging

- `slog` JSON via `logger.From(ctx)` (carries `request_id`, `trace_id`, `user_id`).
- Log at boundaries (request done, job done/failed, external call), not inside every function.
- **No PII or secrets:** mask phone and email, never log tokens, passwords, card or ID data.

## 12. Context, time, concurrency

- `ctx context.Context` is the first parameter of every function that does I/O.
- Use `clock.Clock`, never `time.Now()` directly (tests control time).
- Don't start goroutines in handlers; use a job message. If needed, pass `ctx` and handle errors.

## 13. Messaging (RabbitMQ)

- **Never publish from a service directly.** Write to the outbox inside the transaction (`outbox.Event`, `outbox.Job`, `outbox.Delayed`); the relay publishes.
- **Lean JSON body** for every message: `id`, `type`, `occurredAt`, `data` (`ARCHITECTURE.md` → Message format). Request id, trace and retry info go in AMQP headers. Payload structs live in the module's `events.go`, with `json` tags in `camelCase`.
- **Names:** events `<entity>.<past verb>` (`order.paid`); jobs `<entity>.<action>` (`photo.process`). Queues `<module>.events`, `jobs.<name>`.
- **Thin `data`:** ids and only the fields consumers need; consumers load the rest through the owning module's service. No secrets, card data, ID numbers, chat text.
- **Consumers are idempotent** (`processed_messages`), short, and ack only after commit. Return an error to retry; after 3 attempts the message goes to the DLQ.
- **Breaking payload change** → new type (`order.paid.v2`); keep consuming the old type until its queue is drained.
- **Outbox always** when the message comes from a data change (API or consumer). Publish directly only for retries and scheduler ticks.
- Consumer tests: feed a JSON fixture to the handler; integration tests run RabbitMQ with `testcontainers-go`.

## 14. Sensitive data

- **Chat bodies:** encrypt with `crypto.Encrypt` (AES-256-GCM) in the messaging repository before saving; store `ciphertext`, `nonce`, `key_id`. Decrypt only when returning to a participant or to an admin on a reported thread (audit-logged).
- Keys only from env (`CHAT_ENCRYPTION_KEYS`, `CHAT_ENCRYPTION_ACTIVE_KEY`); never in code, logs or messages.
- KYC files: private bucket, signed URLs ≤ 5 min, every view audit-logged.

## 15. Integrations

- Port interface in `internal/integrations/<provider>/port.go`; `mock/` implements it now, `live/` later.
- Modules get adapters through constructor injection; never import `mock` or `live` directly.
- Fixtures in `mock/fixtures/*.json` shaped like the real provider responses.

## 16. Tests

- **Tests first:** write the failing test, then the code.
- **Unit:** services with fake repositories and a fixed clock; table-driven; name `TestService_Request_slotTaken`.
- **Integration:** repositories and endpoints with `testcontainers-go` (Postgres + PostGIS, Redis); build tag `//go:build integration`; run with `task test:int`.
- **Contract:** endpoint responses validated against `api/openapi.yaml`.
- Every bug fix gets a test that fails before the fix.

## 17. API docs and Bruno

- Every endpoint is in `api/openapi.yaml` with summary, auth, request, response envelope and error codes; Swagger UI (`/docs`) reads it.
- After editing the spec run `task gen` (Go types in `internal/gen/apitypes`, TS types in `api/openapi.d.ts`) and commit the result; CI fails on a diff. Module DTOs may use or alias the generated types.
- Every new endpoint gets a **Bruno request** in `bruno/<module>/`, using `{{baseUrl}}` and env vars from `bruno/environments/local.bru` (no secrets committed). Add example body and a simple assertion (`res.body.success`). Run the collection with `task bruno` (API running).

## 18. Git

- Branch: `feat/<issue>-<slug>`, `fix/…`, `chore/…`, `docs/…`.
- Commits: Conventional Commits with the issue number, e.g. `feat(viewing): expire unanswered requests after 24h (#12)`. The developer commits and opens PRs.
- Generated code (`internal/gen`) is committed; CI fails if `task gen` leaves a diff.
