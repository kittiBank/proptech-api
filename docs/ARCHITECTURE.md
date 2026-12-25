# Architecture overview

## High level

```mermaid
flowchart LR
  subgraph Clients
    web[proptech-web<br/>localhost:3000]
    admin[Admin UI<br/>admin.localhost:3000]
    dev[Bruno · Swagger UI]
  end

  subgraph Backend [proptech-api]
    api[API process<br/>REST /v1 · WebSocket /v1/ws · webhooks · /docs]
    relay[Outbox relay]
    worker[Worker process<br/>RabbitMQ consumers + scheduler]
  end

  subgraph Data
    pg[(PostgreSQL + PostGIS<br/>data · outbox)]
    redis[(Redis<br/>sessions · cache · rate limit · pub/sub · locks)]
    s3[(MinIO / S3<br/>photos · KYC · invoices)]
    mq{{RabbitMQ<br/>events · jobs · delayed · DLQ}}
  end

  subgraph Third [Third parties - mocked]
    oauth[Google / LINE Login]
    pay[Payment gateway]
    msg[SMS · LINE Messaging]
    other[Geocoding · KYC OCR · Vision · Calendar]
  end

  mail[Mailpit<br/>SMTP]
  obs[OTel Collector → Prometheus · Loki · Tempo → Grafana]

  web -->|HTTPS + cookie| api
  admin -->|HTTPS + admin cookie| api
  dev --> api
  web <-.->|WebSocket| api
  web -->|presigned upload| s3

  api --> pg
  api --> redis
  api --> s3
  api --> oauth
  api --> pay
  pay -.->|signed webhook| api

  relay -->|read outbox| pg
  relay -->|publish JSON| mq
  mq -->|consume| worker

  worker --> pg
  worker --> redis
  worker --> s3
  worker --> msg
  worker --> other
  worker --> mail

  api -.-> obs
  worker -.-> obs
```

| Part | Role |
| --- | --- |
| **API** | Stateless. REST, WebSocket, webhooks, Swagger UI. Writes data + an outbox row in one transaction; never publishes to RabbitMQ directly |
| **Outbox relay** | Reads unsent outbox rows, publishes them to RabbitMQ (publisher confirms), marks them sent. Runs inside the worker process |
| **Worker** | Same codebase, `cmd/worker`. RabbitMQ consumers (events and jobs) + a scheduler for daily/periodic jobs |
| **RabbitMQ** | Message broker: domain events, background jobs, delayed jobs, retries, dead-letter queues |
| **PostgreSQL** | Source of truth, plus the outbox table |
| **Redis** | Sessions, cache, rate limits, WebSocket fan-out between API instances, scheduler lock |
| **MinIO** | Files. Clients upload directly with presigned URLs (exception: the profile photo, sent inside `PATCH /me/profile`) |
| **Third parties** | Behind adapters; all `mock` for now. `meta.mock = true` when a response used one |
| **Observability** | Every request, message and job is traced; logs carry `trace_id` |

---

## Inside the API: modular monolith

```mermaid
flowchart TB
  mw[Middleware<br/>request id · recover · logging · CORS · rate limit · session · CSRF · RBAC]
  subgraph Modules
    identity & catalog & search & engagement & posting
    messaging & viewing & billing & promotion
    trust & content & notification & adminmod[admin]
  end
  platform[internal/platform<br/>config · db · httpx · events · mq · crypto · storage · clock]
  integrations[internal/integrations<br/>port + mock adapters]

  mw --> Modules
  Modules --> platform
  Modules --> integrations
```

- **One module per business area**, each with `controller → service → repository` (see `CODE_RULES.md`).
- **A module owns its tables.** Other modules call its service interface or consume its events; never its tables.
- `admin` owns no business tables; it calls other modules' services with admin permissions.

| Module | Owns |
| --- | --- |
| identity | users, credentials, OAuth links, sessions, roles, phone OTP |
| catalog | listings, photos, projects, agents, stations, places, categories |
| search | search read model, saved searches |
| engagement | favorites, compare, recently viewed |
| posting | drafts, submissions, listing quota |
| messaging | threads, messages (encrypted), unread counts |
| viewing | viewing requests, availability, leads |
| billing | packages, orders, payments, cards, credits, invoices, refunds |
| promotion | boosts, featured, homepage pin slots |
| trust | KYC, reports, moderation queue, audit log |
| content | articles, ads, help, legal |
| notification | notifications, preferences, delivery |

---

## Messaging with RabbitMQ

### Outbox (our own table, not a Postgres or RabbitMQ feature)

**Transactional Outbox** is a design pattern. We build it ourselves: a normal `outbox` table (goose migration) plus a relay in the worker.

- **Problem:** writing to the DB and to RabbitMQ can't share one transaction. A crash between the two either loses the message or sends one for data that was never saved.
- **Fix:** the service writes the data **and** an outbox row in the same transaction. The relay reads unsent rows and publishes them. If RabbitMQ is down, rows wait in the table; nothing is lost.
- **Delivery is at-least-once**, so every consumer is idempotent.

```sql
CREATE TABLE outbox (
  id           uuid PRIMARY KEY,             -- = message id
  exchange     text        NOT NULL,         -- proptech.events | proptech.jobs | proptech.delayed
  routing_key  text        NOT NULL,         -- viewing.requested
  payload      jsonb       NOT NULL,         -- message body (format below)
  headers      jsonb       NOT NULL DEFAULT '{}', -- x-request-id, traceparent
  delay_ms     bigint,                       -- delayed jobs only
  created_at   timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz,                  -- NULL = not sent yet
  attempts     int         NOT NULL DEFAULT 0,
  last_error   text
);
CREATE INDEX outbox_unpublished ON outbox (created_at) WHERE published_at IS NULL;
```

```mermaid
sequenceDiagram
  participant S as Service
  participant DB as Postgres
  participant R as Relay (worker)
  participant MQ as RabbitMQ
  participant C as Consumer (worker)
  S->>DB: BEGIN · write data · insert outbox row · COMMIT
  loop every 1 s
    R->>DB: SELECT unsent LIMIT 100 FOR UPDATE SKIP LOCKED
    R->>MQ: publish (wait for confirm)
    R->>DB: set published_at
  end
  MQ->>C: push to bound queues
  C->>C: skip if message id already processed · handle · ack
```

- RabbitMQ never reads the database; the relay pushes to it.
- Sent rows older than `OUTBOX_RETENTION_DAYS` (7) are deleted by the `outbox.cleanup` job; unsent rows are never deleted.
- A publish failure is recorded on the row (`attempts`, `last_error`) and retried on the next poll.

### When to use the outbox

| Case | Outbox? | Why |
| --- | --- | --- |
| API service changes data and emits an event or job | **always** | must commit with the data |
| Consumer changes data and emits a follow-up event (`viewing.expire` → `viewing.expired`) | **always** | same reason |
| Retry of a failed message (to `proptech.delayed`) | no, publish directly | the message already lives in RabbitMQ; publish the retry (confirmed), then ack the original |
| Scheduler tick (`listing.expire` daily) | no, publish directly | no data to commit with; the next run covers a failure |

All direct publishes wait for publisher confirms.

### Topology

| Exchange | Type | Used for | Routing key |
| --- | --- | --- | --- |
| `proptech.events` | topic | domain events (fan-out to every interested module) | event type, e.g. `listing.submitted` |
| `proptech.jobs` | direct | background tasks (one consumer group per job) | job name, e.g. `photo.process` |
| `proptech.delayed` | `x-delayed-message` (plugin, `x-delayed-type: direct`) | run later: `viewing.expire` (+24 h), retries with backoff | job name; retries `retry.<queue>` |
| `proptech.dlx` | topic | dead letters after the last retry | the queue name (`notification.events`) |

| Queue | Bound to | Consumer |
| --- | --- | --- |
| `notification.events` | `proptech.events`: `viewing.*`, `message.sent`, `listing.*`, `order.paid`, `kyc.*` | send in-app / email / LINE |
| `catalog.events` | `proptech.events`: `user.deleted` | take down a closed account's listings |
| `search.events` | `proptech.events`: `listing.*` | update the search read model |
| `trust.events` | `proptech.events`: `listing.submitted`, `report.opened` | moderation queue, auto-hide |
| `billing.events` | `proptech.events`: `listing.approved`, `listing.rejected` | start promotion / refund |
| `jobs.<name>` | `proptech.jobs` and `proptech.delayed` (key = job name) | one queue per job (table below) |
| `<queue>.dlq` | `proptech.dlx` (key = `<queue>`) | inspect and replay manually |

- **Queues:** durable, quorum type. **Messages:** persistent.
- **Ack:** after the handler commits. **Prefetch:** 10 per consumer (configurable).
- **Every queue** is also bound to `proptech.delayed` with key `retry.<queue>`, and its `<queue>.dlq` to `proptech.dlx` with key `<queue>`. Retries and dead letters are routed by **queue name**, not by the message type, so they reach only the consumer that failed (an event with several consumers is not handled again by the ones that succeeded).
- **Retry:** on failure, republish to `proptech.delayed` (key `retry.<queue>`) with backoff 5 s → 1 min → 10 min (`RABBITMQ_RETRY_DELAYS`): 3 retries, 4 tries in all; the 4th failure → `proptech.dlx` → `<queue>.dlq`. A malformed body goes to the DLQ at once.
- **Safety net:** each queue also has `x-dead-letter-exchange: proptech.dlx` (key `<queue>`), so a message RabbitMQ gives up on (quorum delivery limit, e.g. a worker that crashes on it) still lands in the DLQ.
- **Idempotency:** consumers store `(consumer, message_id)` in `processed_messages`; a duplicate is acked and skipped.
- **Library:** `rabbitmq/amqp091-go`.

### Message format (JSON)

The body is kept **lean: 4 fields**. Metadata goes in AMQP properties and headers.

```json
{
  "id": "01JDX3K8Q2M7V5ZC9N4T6B1R0A",
  "type": "viewing.requested",
  "occurredAt": "2026-11-27T03:15:00Z",
  "data": {
    "viewingId": "01JDX3K8Q2M7V5ZC9N4T6B1R0B",
    "listingId": "01JDW9Z8Y7X6W5V4T3S2R1Q0P9",
    "buyerId": "01JDV1M2N3P4Q5R6S7T8V9W0X1",
    "listerId": "01JDV4A5B6C7D8E9F0G1H2J3K4"
  }
}
```

| Body field | Rule |
| --- | --- |
| `id` | UUIDv7; also AMQP `message_id`; idempotency key |
| `type` | events `<entity>.<past verb>` (`order.paid`); jobs `<entity>.<action>` (`photo.process`). Breaking change → new type (`order.paid.v2`) |
| `occurredAt` | UTC RFC 3339 |
| `data` | **thin**: ids + only the fields consumers need; consumers load more through the owning module's service. Never secrets, card data, ID numbers or chat text |

| AMQP property / header | Value |
| --- | --- |
| `content_type` | `application/json` |
| `delivery_mode` | `2` (persistent) |
| `message_id` / `type` | same as body `id` / `type` |
| `x-request-id` | original API request id (logs) |
| `traceparent` | OpenTelemetry context (tracing) |
| `x-attempt` | set on retries (2, 3…) |
| `x-delay` | delayed messages, ms |
| `x-last-error` | set on retries, short reason |

### More examples

**Delayed job** (`proptech.delayed`, key `viewing.expire`, header `x-delay: 86400000`)
```json
{ "id": "01JDX3K8Q2M7V5ZC9N4T6B1R0C", "type": "viewing.expire",
  "occurredAt": "2026-11-27T03:15:00Z", "data": { "viewingId": "01JDX3K8Q2M7V5ZC9N4T6B1R0B" } }
```
The consumer checks the request is still `requested`; if it was already confirmed it just acks.

**Job** (`proptech.jobs`, key `photo.process`)
```json
{ "id": "01JDX4P0Q1R2S3T4V5W6X7Y8Z9", "type": "photo.process",
  "occurredAt": "2026-11-27T03:20:11Z",
  "data": { "photoId": "01JDX4B…", "objectKey": "listing-photos/originals/01JDX4B.jpg" } }
```

**Event with several consumers** (`proptech.events`, key `order.paid` → billing + notification)
```json
{ "id": "01JDX5…", "type": "order.paid", "occurredAt": "2026-11-27T03:30:05Z",
  "data": { "orderId": "01JDX5A…", "userId": "01JDV4A5…" } }
```

**Retry** — same body and `id`, republished to `proptech.delayed` with key `retry.notification.events` and headers `x-attempt: 3`, `x-delay: 60000`, `x-last-error: "smtp timeout"` (the second retry). Backoff 5 s → 1 min → 10 min, then `proptech.dlx` (key `notification.events`) → `notification.events.dlq` (inspect and replay in the management UI, port 15672).

### Scheduled jobs

Periodic jobs (daily expiry, digests, reconciliation) run from a scheduler in the worker (`go-co-op/gocron`, cron times in `SCHEDULER_TIMEZONE`, Asia/Bangkok). A Redis lock (`SET NX`, key `scheduler:lock:<job>`) makes sure only one worker instance fires each run; the key is left to expire (`SCHEDULER_LOCK_TTL`) instead of being deleted, so an instance whose timer fires a moment later can't take the same run. The scheduler just publishes a job message, so the work itself goes through the normal queue, retries and DLQ.

| Platform job | Schedule (env) | Does |
| --- | --- | --- |
| `outbox.cleanup` | `OUTBOX_CLEANUP_CRON` (03:00) | delete sent outbox rows older than `OUTBOX_RETENTION_DAYS` (7) |
| `processed_messages.cleanup` | `PROCESSED_MESSAGES_CLEANUP_CRON` (03:30) | delete idempotency records older than `PROCESSED_MESSAGES_RETENTION_DAYS` (30) |

### Worker process

`cmd/worker` runs the relay, the consumers and the scheduler. On start it declares the whole topology (idempotent). It fails fast when Postgres, RabbitMQ or Redis is unreachable or the RabbitMQ connection drops; the container restarts and reconnects. `/healthz` and `/readyz` (Postgres, RabbitMQ, Redis) are served on `WORKER_HTTP_ADDR` (`:8081`, inside the Compose network only; `worker healthcheck` is the container healthcheck). On SIGTERM it stops taking messages, requeues the buffered ones and lets in-flight handlers finish (`RABBITMQ_HANDLER_TIMEOUT`).

- **Consumer = queue + handler.** A handler runs inside one transaction with its `processed_messages` record (`outbox.Inbox`), so its writes and follow-up outbox messages commit together with "handled", then the message is acked.

---

## Background jobs and consumers

| Job / consumer | Trigger | Does |
| --- | --- | --- |
| `photo.process` | job, after upload confirm | resize, strip EXIF, perceptual hash |
| `photo.scan` | job, after `photo.process` | flag phone numbers/watermarks (mock vision) |
| `listing.auto_review` | event `listing.submitted` | auto-approve / reject / human queue |
| `viewing.expire` | delayed job, request + 24 h | expire if still `requested`, notify both sides |
| `listing.expire` | scheduler, daily | expire; warn 3 days before |
| `promotion.start` / `end` / `bump` | event `listing.approved` · delayed · scheduler 08:00 | run promotions |
| `saved_search.digest` | scheduler, daily | match new listings, notify |
| `price_drop.notify` | event `listing.price_changed` | notify favoriters |
| `notification.send` | events (see `notification.events`) | email, LINE, in-app + WebSocket push |
| `payment.reconcile` | scheduler, every 15 min | re-check pending orders with the gateway |
| `invoice.generate` | event `order.paid` | PDF to MinIO |
| `user.data_export` | job, on request | build zip, email link |
| `user.data_export_expire` | delayed job, when the link ends | delete the zip |
| `user.closed_sweep` | scheduler, daily (`ACCOUNT_DELETE_SWEEP_CRON`) | queue `user.anonymise` for accounts closed ≥ `ACCOUNT_DELETE_GRACE_DAYS` ago |
| `user.anonymise` | job, one per closed account | remove personal data in every module (`identity.DataOwner`), keep the bare row |
| `retention.sweep` | scheduler, daily | apply the retention table |

---

## Example flow: buyer requests a viewing

```mermaid
sequenceDiagram
  participant B as Buyer (web)
  participant A as API
  participant DB as Postgres
  participant MQ as RabbitMQ
  participant W as Worker
  participant L as Lister (web)
  B->>A: POST /me/threads/:id/viewings
  A->>DB: check slot · insert request · outbox(viewing.requested) · outbox(viewing.expire, delay 24h)
  A-->>B: 201 { success, data: viewing, meta }
  DB-->>MQ: relay publishes both messages
  MQ->>W: viewing.requested → notification.events
  W->>L: WebSocket viewing.updated + notification
  Note over MQ,W: 24 h later jobs.viewing.expire fires → expire if still requested
```

## Payment flow (mock gateway)

```mermaid
sequenceDiagram
  participant U as User
  participant A as API
  participant G as Gateway (mock adapter)
  U->>A: POST /me/orders → POST /me/orders/:id/pay
  A->>G: create PromptPay charge
  G-->>A: charge pending (meta.mock = true)
  A-->>U: QR + pending
  G-->>A: signed webhook (after 5 s or /v1/dev/payments/:id/complete)
  A->>A: verify signature · idempotent · order paid · outbox(order.paid)
  U->>A: polls GET /me/orders/:id → paid
```

---

## Chat encryption

- **Message bodies are encrypted with AES-256-GCM in the app before saving.** The database stores only `ciphertext`, `nonce` and `key_id`; anyone reading the DB or a backup sees no chat text.
- **Plain columns** (needed for queries): thread id, sender id, created at, read state. Attachments go to a private bucket.
- **Key:** one keyring for every encrypted field (chat, TOTP secrets, ID numbers): `ENCRYPTION_KEYS` env (`id:base64,…`, 32-byte keys) and `ENCRYPTION_ACTIVE_KEY`. New data uses the active key; old data decrypts with its `key_id`, so keys can rotate.
- **Associated data:** every value is sealed with its purpose and row (`chat.message:<id>`, `identity.totp:<id>`) as AES-GCM associated data, so a ciphertext copied to another column or row fails to decrypt.
- **Who can read:** the two participants through `/me/threads/`*. **Admins only for reported threads**, through `GET /v1/admin/reports/:id/messages`, and every read is written to the audit log.
- Chat text never appears in logs, events or RabbitMQ messages (`message.sent` carries ids only).
- Encryption lives in `internal/platform/crypto` (`Keyring.Encrypt/Decrypt` → `Sealed{Ciphertext, Nonce, KeyID}`); the messaging repository encrypts on write and decrypts on read.

---

## API docs

- Contract: `api/openapi.yaml` (OpenAPI 3.1), served at `GET /v1/openapi.yaml`.
- **Swagger UI** at `GET /docs`, on local and staging only (`DOCS_ENABLED=true`). Try requests with the session cookie from login.
- **Bruno** collection in `bruno/` for manual testing (see `CODE_RULES.md`).

---

## Security boundaries

| Layer | Control |
| --- | --- |
| Edge | CORS for web and admin origins, rate limits, request size limits |
| Session | opaque id in `httpOnly` cookie, stored in Redis; admin cookie separate, 2FA, 30 min idle |
| Access | RBAC middleware per route; ownership checks in services |
| Data | chat encrypted (AES-256-GCM); KYC files in a private encrypted bucket, signed URLs ≤ 5 min; sensitive reads audit-logged |
| Messages | no secrets or PII text in RabbitMQ payloads |
| Secrets | env vars; never in code or git |

## Local runtime (Docker Compose)

| Service | Port |
| --- | --- |
| api (+ Swagger UI `/docs`) | 8080 |
| worker (consumers, relay, scheduler) | — |
| postgres (PostGIS) | 5432 |
| redis | 6379 |
| rabbitmq (+ delayed message plugin) / management UI | 5672 / 15672 |
| minio / console | 9000 / 9001 |
| mailpit | 8025 |
| grafana | 3001 |
| prometheus, loki, tempo, otel-collector | internal |

## Scaling path (not now)

- More `api` and `worker` containers; RabbitMQ spreads messages across consumers, Redis fans out WebSocket events.
- Read replica for search; Meilisearch/OpenSearch if Postgres is not enough.
- Split a module into its own service only when needed; its events on `proptech.events` are already the boundary.
