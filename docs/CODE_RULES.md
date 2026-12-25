# Code rules

One way to write code across the whole project. If a rule doesn't fit a case, ask and update this file.

## 1. Folder structure

```
cmd/
  api/main.go             # wires config, db, modules, routes
  worker/main.go          # wires consumers, outbox relay, scheduler
  migrate/main.go         # goose: up | down | status | reset | create <name>
  seed/main.go            # loads FE mock fixtures; lists every module's seeder
api/openapi.yaml          # contract (edit by hand); api/openapi.d.ts = generated TS types for the FE
internal/
  platform/               # shared, no business logic
    config/  db/  httpx/  middleware/  apperr/  clock/  logger/  health/  redisx/
    crypto/               # AES-256-GCM keyring (ENCRYPTION_KEYS) for chat, TOTP, ID numbers
    storage/              # S3/MinIO: presigned PUT/GET URLs, Stat, Put, Get, Remove, /readyz check
    mail/                 # SMTP sender (Mailpit locally), MIME with Thai subjects, Mask for logs
    mq/                   # RabbitMQ: message format, topology, confirmed publisher, consumer runner
    outbox/               # outbox Writer (Event/Job/Delayed), Relay, Inbox (processed_messages), cleanup jobs
    scheduler/            # gocron + Redis lock; ticks publish job messages
    ids/                  # UUIDv7 ids, stable seed ids, strict parsing
    seed/                 # seed runner, fixtures, Upsert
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
      seed.go             # Seeder() for `task seed`, if the module owns tables
      consumers.go        # RabbitMQ handlers this module owns
      routes.go           # Register(r chi.Router, deps)
      *_test.go
  integrations/             # Modes (INTEGRATION_<NAME>), MarkMock, LoadFixture
    <provider>/ port.go  mock/  live/
    devoutbox/              # Redis list of SMS/LINE the mocks "sent"
    devapi/                 # /v1/dev/* routes (DEV_ENDPOINTS_ENABLED)
db/migrations/            # goose SQL: 20261201120000_create_listings.sql (embedded into the binaries)
db/schema.sql             # full schema after all migrations (`task db:schema`, never edit by hand)
db/seed/fixtures/         # JSON exported from the FE mocks (`task seed:export`, never edit by hand)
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

- **Repositories** take the base `*gorm.DB` and run every query through `db.Conn(ctx, r.db)`: it uses the service's transaction when there is one, and binds `ctx`.
- A `Do` inside another `Do` joins the outer transaction (no savepoints).
- **Tables:** plural `snake_case`; columns `snake_case`; every table has `id uuid`, `created_at`, `updated_at`; soft delete only where retention needs it (`deleted_at`).
- **Append-only tables** (rows never change: messages, ledgers, logs, consents) have no `updated_at` and no trigger. Mark them in `docs/DATA_MODEL.md`.
- **Foreign keys only inside a module.** A column pointing to another module's table is a plain `uuid` with an index; that module's service or events keep it consistent.
- Every table with `updated_at` gets the trigger from the baseline migration: `CREATE TRIGGER <table>_set_updated_at BEFORE UPDATE ON <table> FOR EACH ROW EXECUTE FUNCTION set_updated_at();`
- **Design:** tables follow `docs/DATA_MODEL.md`. A module issue that changes its tables updates that file in the same PR.
- **Migrations:** one file per change (`task migrate:create -- create_listings`), with a working `Down`; never edit a merged migration. Run with `task migrate`; `task up:app` runs them in the `migrate` container before the API starts.
- **Schema file:** after adding a migration run `task db:schema` and commit `db/schema.sql` with it; review the schema change there. CI fails if it is out of date.
- **IDs:** UUIDv7 generated in Go (`ids.New()`); parse path ids with `ids.Parse` (canonical form only).
- **ORDER BY with values:** pass `clause.OrderBy{Expression: …}`; GORM silently ignores `Order(gorm.Expr(…))`.
- **Seed data:** from the FE mocks only. Each module that owns tables adds `Seeder(g)` in its `seed.go` (read fixtures → map to rows with `ids.Seed("<kind>", feID)` → `seed.Upsert`) and registers it in `cmd/seed`, dependencies first. Seeds must be re-runnable. New datasets: add them to `scripts/seed_export.mts`, then `task seed:export`.
- **Money:** `int64` satang in the database and services, baht in JSON: convert in the DTO with `platform/money`. **Time:** `time.Time` in UTC, `timestamptz`.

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
7. `RateLimit` (Redis): per route inside the service, not a global middleware (`internal/platform/ratelimit`, fixed windows; rules from env)
8. `Session` (loads user from the `ph_session` cookie, sends the session's `X-CSRF-Token` response header)
9. `CSRF` (writes only): Origin/Referer must be an allowed origin; signed-in writes must send `X-CSRF-Token`, except register, login and OAuth sign-in (they start a new session, so a leftover cookie must not block them; `SkipTokenCheck`)
10. `RequireAuth` / `RequireRole(...)` per route group

1–6 are in `internal/platform/middleware` (BE-04); 8–10 in `internal/platform/auth` (BE-10).
Sessions are opaque random tokens in Redis (`internal/platform/session`, only the SHA-256 is a key); passwords are argon2id (`internal/platform/password`). A module that needs the user reads `auth.UserID(ctx)` / `auth.FromContext(ctx)`, never the cookie.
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
- **Consumers are idempotent** (`processed_messages`), short, and ack only after commit. Return an error to retry; after 3 retries (4 tries) the message goes to `<queue>.dlq`. Error messages end up in the `x-last-error` header and logs: no personal data in them.
- **Writing:** services take `*outbox.Writer` and call `Event`, `Job` or `Delayed` inside `TxManager.Do` (outside a transaction they return `outbox.ErrNoTx`). Payload structs implement `MessageType() string`.
- **Consuming:** a module exposes `Consumers() []mq.Consumer` in its `consumers.go` (`mq.EventConsumer("<module>.events", patterns, h)` or `mq.JobConsumer("<name>", h)`) and `cmd/worker` lists it. The handler already runs in a transaction: repositories pick it up with `db.Conn`.
- **Scheduled jobs:** add them in `cmd/worker` with `scheduler.PublishJob`; the cron time comes from env.
- **Breaking payload change** → new type (`order.paid.v2`); keep consuming the old type until its queue is drained.
- **Outbox always** when the message comes from a data change (API or consumer). Publish directly only for retries and scheduler ticks.
- Consumer tests: feed a JSON fixture to the handler; integration tests run RabbitMQ with `testcontainers-go`.

## 14. Sensitive data

- **Chat bodies:** encrypt with `Keyring.Encrypt` (AES-256-GCM) in the messaging repository before saving; store `ciphertext`, `nonce`, `key_id`. Decrypt only when returning to a participant or to an admin on a reported thread (audit-logged).
- **Associated data is required:** pass `<module>.<field>:<row id>` (e.g. `chat.message:01J…`) to `Encrypt` and the same to `Decrypt`, so ciphertexts can't be swapped between rows or purposes.
- Keys only from env (`ENCRYPTION_KEYS`, `ENCRYPTION_ACTIVE_KEY`), one keyring for every encrypted field; never in code, logs or messages.
- KYC files: private bucket, signed URLs ≤ 5 min, every view audit-logged.

## 15. Integrations

- Port interface in `internal/integrations/<provider>/port.go`; `mock/` implements it now, `live/` later.
- Modules get adapters through constructor injection; never import `mock` or `live` directly.
- Fixtures in `mock/fixtures/*.json` shaped like the real provider responses; embed them and read with `integrations.LoadFixture[T]`.
- Every mock call runs `integrations.MarkMock(ctx)`. A provider's mode comes from `INTEGRATION_<NAME>` (`config.Integrations`); `cmd/*` picks the mock or live adapter from it.
- Mock SMS/LINE "send" by writing to `devoutbox.Store`; developers read it at `GET /v1/dev/outbox`. Other dev helpers (fake consent page, payment webhooks) go in `integrations/devapi`.
- **Files:** browsers upload and download with presigned URLs (`storage.PresignPut/PresignGet`, TTLs `STORAGE_UPLOAD_URL_TTL`, `STORAGE_DOWNLOAD_URL_TTL`); the confirm endpoint checks the object with `Stat` before using it. The API never proxies file bytes. Only exception: the profile photo, a small data URL in `PATCH /me/profile` (FE contract, BE-12); that route has its own `BodyLimit`, and the photo is checked by content and stripped of metadata.
- **Personal data (PDPA):** a module that stores it implements `identity.DataOwner` (export + erase) and is listed in `cmd/worker`; modules showing what a user published consume the event `user.deleted`.
- **One-time codes** go through `internal/platform/otp` (Redis, hash only, limited tries).
- **Email** goes through `mail.Sender`; log recipients only with `mail.Mask`.

## 16. Tests

- **Tests first:** write the failing test, then the code.
- **Unit:** services with fake repositories and a fixed clock; table-driven; name `TestService_Request_slotTaken`.
- **Integration:** repositories and endpoints with `testcontainers-go` (Postgres + PostGIS, Redis); build tag `//go:build integration`; run with `task test:int`. `testinfra.StartDB(t)` gives a migrated database.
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
