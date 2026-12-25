# Dev log

What was built, per issue. Newest on top. Add an entry when an issue is done (see `CLAUDE.md`).

## Template

```md
## YYYY-MM-DD · #<issue> <title>

- **Branch:** feat/<issue>-<slug>
- **Done:** what was built (endpoints, tables, jobs)
- **API:** endpoints moved to ✅ in API_SPEC.md
- **Tests:** what is covered
- **Decisions:** choices made and why (link ADR if any)
- **Follow-ups:** things found but out of scope
- **PR:** #<pr>
```

---

## 2026-12-25 · #13 Catalog: listings, projects, agents, stations, places, categories

- **Branch:** feat/13-catalog
- **Done:**
  - Migration `create_catalog`: the 13 catalog tables except `listing_daily_stats`, plus `agent_profiles` (identity) and `leads` (viewing)
  - Module `catalog`: the 11 public endpoints; `UserListings` in the worker takes listings down on `user.deleted` (queue `catalog.events`) and is a `DataOwner`
  - Module `viewing`: only `leads` for now (enquiry form, `DataOwner`); BE-18 and BE-21 build on it
  - identity: `Posters`, `AgentBySlug` for other modules; agent profiles are exported and erased with the account
  - Platform: `geo.Point` (PostGIS), `money`, `db.TextArray`, `httpx.ListWithMeta`, `httpx.ErrorWithData`. Config `CATALOG_*`
  - Seeders: 176 listings, 20 projects, 14 stations, landmarks, 65 posters (no password, so nobody can sign in as them). New fixture `places.json`. Bruno `catalog/*`
- **API:** §4.3 except `/geo/*` → ✅. The spec gains `ListingGone` (410 with `data`) and 403 on enquiries
- **Tests:** unit: visibility, mapping, enquiry rules, filters, bad queries, posters, leads, config, geo, money, text arrays. Integration, responses checked against the spec: every seeded listing, project and agent compared with the FE's data, nearby order, counts, enquiry → lead, account closed → erased
- **Decisions (developer, 2026-12-25):**
  - Money is baht in JSON, for every module; satang stays in the database
  - A closed listing is 410 `gone` and still sends the listing in `data`
  - Sample photos keep their Unsplash links; real ones are object keys
  - Owners have no agent profile: reply time and language come from env
- **Also chosen while building:**
  - Pending, rejected and hidden listings are 404; expired ones are 410 with reason `removed`
  - An enquiry on a closed listing is 404
  - The card shows the closest station; the FE mock shows the one the lister named (19 listings differ)
  - A hidden exact location is rounded to about 100 m
  - Landmarks have no coordinates in the FE, so the seeder places them at the right distance from their station
- **Follow-ups:**
  - FE: read `data` from a 410; add `form` to `LeadChannel`
  - `isPinned` is left out until BE-24, `idVerified` is false until BE-25
  - Views are not counted yet, and enquiries do not notify the lister yet (BE-18, BE-27)
  - Listing codes (`PH-…`) need a sequence when posting is built (BE-17); real photos must be deleted from MinIO when an account is erased
  - The FE sample listing `riverside-2br-charoen-nakhon` names station S7, which has no area data; the seeder skips that link
  - Behind a proxy the enquiry limit sees the proxy's IP (same as sign-in): trust X-Forwarded-For
- **PR:** —

## 2026-12-25 · #13 CI: "db/schema.sql is stale" when it was not

- **Branch:** feat/13-catalog (same branch as #13)
- **Done:** `scripts/db_schema.sh` uses `awk` instead of `cat -s`. The CI runner is now Ubuntu 26.04, whose `cat` (uutils 0.10) drops a single blank line when a read chunk starts on it; the #12 schema was the first with a blank line exactly there
- **API:** no change
- **Tests:** reproduced in an `ubuntu:26.04` container; the new filter is right for 2,145 split positions there
- **Follow-ups:** —
- **PR:** —

## 2026-12-25 · #12 Account: profile, onboarding, password, OTP (mock), sessions, export, delete

- **Branch:** feat/12-account
- **Done:**
  - Migration `create_account`: `data_exports`, `notification_preferences`, `users.anonymised_at`
  - identity: the 9 account endpoints; profile photo (content check, metadata removed, public random name); worker `Privacy` jobs `user.data_export`, `user.data_export_expire`, `user.closed_sweep`, `user.anonymise`; event `user.deleted`; `DataOwner` interface for other modules
  - `internal/integrations/sms` (port + mock), `internal/platform/otp`, `session.DeviceName` (sessions store the browser), `middleware.RouteLimit`
  - Module `notification`: preferences only (defaults from env, rows only for differences); BE-27 builds on it
  - Config `ACCOUNT_*`, `NOTIFICATION_DEFAULT_*`; the worker now needs `STORAGE_*`. Seeder: the demo account has a phone, not verified. Bruno `account/*`
- **API:** `GET` + `PATCH /me/profile`, `PATCH /me/onboarding`, `POST /me/password`, `/me/phone/otp`, `/me/phone/verify`, `/me/sessions/revoke-others`, `/me/data-export`, `DELETE /me` → ✅. The spec gains 400/403/409/429 where they can happen
- **Tests:** unit: service rules, photo parsing (fuzzed), export zip, anonymising, OTP adapter, config, body limit. Integration, responses checked against the spec: every endpoint, photo in MinIO, code and its limits, export link → expiry, delete → sign up again → sweep → anonymise
- **Decisions (developer, 2026-12-25):**
  - The photo stays a data URL in `PATCH /me/profile`, as the FE sends it: the one exception to "files never pass through the API"
  - `notification_preferences` now instead of in BE-27
  - Delete closes the account at once, without self-restore; the email and Google/LINE accounts can sign up again
  - A password change signs out the other devices, not this one
- **Also chosen while building:**
  - Wrong current passwords count per user with the login limit; Google/LINE-only accounts get 409 `password_not_set` and use forgot-password
  - Asking for an export again while one is on its way returns the same job
  - Consents stay after anonymising, as proof
- **Follow-ups:**
  - FE: `MOCK_OTP_CODE` is 123456, ours is 000000; show the API message on 409/429 in the password form
  - Every later module with personal data must become a `DataOwner`; listings, threads and viewings must react to `user.deleted`
  - A failed export stays `pending` (its job is in the DLQ) and the user can ask again after 24 h; nothing sets `failed` yet
  - `HTTP_READ_TIMEOUT` (15 s) may be short for a 5 MB photo on a slow connection
  - Support has no tool to restore a closed account during the grace period (BE-28)
- **PR:** —

## 2026-12-25 · #8 Two flaky CI tests

- **Branch:** feat/12-account (same branch as #12)
- **Done:**
  - `TestWorker_runsAJobFromTheOutbox`: Go's `Shutdown` waits about 5 s for a connection that never sent a request, longer than the shutdown timeout. The worker now closes such connections and stops cleanly instead of returning an error
  - `TestRunner_duplicateSkipped`: the test's fake inbox let two copies of a message run at once; it now locks per message like the real one
- **API:** no change
- **Tests:** a new unit test fails with the CI error before the fix
- **Follow-ups:** —
- **PR:** —

## 2026-12-23 · #11 Identity: OAuth Google/LINE (mock) + linked accounts

- **Branch:** feat/11-oauth-linked-accounts
- **Done:**
  - Migration `create_oauth_accounts`: a provider account belongs to one user, a user has one account per provider
  - `internal/integrations/oauth`: port (`Adapter.Profile(code)`), `mock/` with 3 Google and 3 LINE test users (normal, same email as the demo account, unverified or missing email) and one-time codes in Redis
  - `GET /v1/dev/oauth/:provider`: fake consent page; returns to `redirect_uri` with `code` + `state` (only origins in `CORS_ALLOWED_ORIGINS`), or shows the codes
  - identity: `OAuthLogin`, `LinkAccount`, `UnlinkAccount`, `Profile` (`ProfileDto` builder, for BE-12 to reuse); `session.Store.List`; `httpx.DecodeOptional`
  - Seeder: demo account has Google linked, like the FE mock. Config: `DEV_OAUTH_CODE_TTL` (default 5m)
  - Bruno `auth/oauth-google`, `account/*`, `dev/oauth-consent`
- **API:** `POST /auth/oauth/:provider`, `POST` + `DELETE /me/linked/:provider`, `GET /dev/oauth/:provider` → ✅. New optional body `{ code }` and 4xx codes in the spec. API_SPEC §5 totals now count the BE-10 endpoints too
- **Tests:** unit: service rules, mock adapter, consent page (open redirect, escaping), optional body, config. Integration, responses checked against the spec: sign-up, link, unlink, codes, same email, concurrent first sign-in, seeded demo account, session list. By hand: the real API with curl and Bruno
- **Decisions (developer, 2026-12-23):**
  - `code` is optional: without it the mock signs in a fixed test user, so the FE works unchanged. Live adapters must refuse an empty code
  - Same email: link only when the provider and our account both verified it, else 409 `account_exists`
  - Unlinking the only sign-in method → 409 `last_sign_in_method`
  - `ProfileDto` now, with a generic device name (BE-12) and the FE's default notifications (BE-27)
- **Also chosen while building:**
  - Linking without a code uses the user's own email, like the FE mock (a fixed user could be linked only once)
  - OAuth sign-up records the terms and privacy consents (the sign-in page says signing in accepts them), marketing off
  - A password reset on an account with an unverified email removes its linked providers, so whoever registered someone else's email can't keep access
- **Follow-ups:**
  - BE-12: account deletion must remove `oauth_accounts` rows, or that Google/LINE account can't sign up again; store the browser name in the session
  - FE (INT-11): show the API message on 409 instead of the generic toast; redirect + callback page with a `state` check before going live
  - Live LINE has no "email verified" flag; the mock treats a shared email as verified. Decide before the live adapter
- **PR:** —

## 2026-12-23 · #10 BE-10 manual test + go.mod tidy

- **Branch:** fix/10-go-mod-tidy
- **Done:** `golang.org/x/crypto` is a direct dependency in `go.mod` (`go mod tidy`); fixes the Lint job, red on main since #39
- **API:** no change
- **Tests:** by hand against the running API + worker + Mailpit: register, duplicate email, me, verify (old link refused after resend, never signs in), logout, login with a leftover cookie (#40), CSRF token and foreign origin, forgot/reset (weak password, reused link, every device signed out), lockout after 5 failed logins. Unit, integration, lint and `gen:check` pass
- **Follow-ups:**
  - A successful login or password reset doesn't clear the failed-login count for that email, so earlier typos still count towards the 5 in the window

## 2026-12-11 · #40 Leftover session blocked register/login (403)

- **Branch:** fix/40-csrf-session-start
- **Done:** `auth.Middleware.SkipTokenCheck(paths...)`; identity exports `SessionStartPaths` (register, login) and `cmd/api` wires them. A request that still carries a `ph_session` cookie can register or log in again without `X-CSRF-Token`; the Origin/Referer check still applies
- **API:** no status change; OpenAPI intro and CODE_RULES §8 note the exception
- **Tests:** unit: session-start paths skip the token, foreign origin still 403, other writes and prefix paths still need the token. Integration: register → register again and log in with the same cookie jar, no token → 201/200; foreign origin → 403; logout without token → 403 (fails without the fix)
- **Decisions:** skip only the token check, not the origin check, so a cross-site page still can't sign a browser in (login CSRF). Exact path match, because CSRF runs before routing
- **Follow-ups:**
  - Register doesn't end the caller's old session the way login does (it stays in Redis until it expires)
  - `TestWorker_runsAJobFromTheOutbox` flaked on CI (`health server shutdown: context deadline exceeded`, main run after #38)
  - Lint fails on main: `golang.org/x/crypto` must be a direct dependency in `go.mod` (`go mod tidy`)

## 2026-12-09 · #10 Identity: auth, sessions, CSRF, RBAC

- **Branch:** feat/10-identity-auth
- **Done:**
  - Migration `create_identity_users`: `users` (unique `lower(email)` among undeleted, CHECKs on enums), `auth_tokens` (hash only, purpose, expiry, single use), `user_consents` (append-only, version per document)
  - `internal/platform/password` (argon2id PHC strings, rehash on old params, `DummyVerify` for unknown emails), `ratelimit` (Redis fixed windows, hashed keys), `session` (opaque 256-bit token, Redis keyed by its SHA-256, per-user index, sliding idle TTL + max lifetime, cookie helpers), `auth` (Session/CSRF middleware, `RequireAuth`, `RequireRole`, principal in ctx)
  - Module `identity`: register, login, logout, me, verify-email, resend-verification, forgot-password, reset-password; consents recorded at sign-up; jobs `user.send_verification_email` / `user.send_password_reset` through the outbox; worker `Mailer` mints the token (only the hash stored, older links voided) and sends a Thai text + HTML email
  - Seeder `identity`: FE demo account somying@example.com / Password1 (verified, onboarded, seeker)
  - Config + `.env.example`: `SESSION_*`, `PASSWORD_ARGON2_*`, `AUTH_*` limits and link TTLs, `LEGAL_*_VERSION`, `WEB_URL` (worker); CORS exposes `X-CSRF-Token`
  - OpenAPI: cookie `ph_session`, `/auth/me` 200 `null` when signed out, 403/429 where they happen, CSRF notes; `apispec.Contract` validates real responses against the spec
  - Bruno `auth/*`
- **API:** `/auth/register`, `/auth/login`, `/auth/logout`, `/auth/me`, `/auth/verify-email`, `/auth/resend-verification`, `/auth/forgot-password`, `/auth/reset-password` → ✅
- **Tests:** unit: password hash/verify/rehash/malformed; rate limit windows; session create/get/slide/max lifetime/delete user; middleware (cookie, CSRF origin + token, blocked user, roles); service rules (validation, duplicate email, wrong password = unknown email, per-email lockout, blocked account after correct password, rehash, tokens bad/used/expired, idempotent verify, reset signs out everywhere, limits); mailer (link, hash stored, older links voided, skips verified/blocked/gone, send error retried, no email in errors); config. Integration (Postgres + Redis, cookie-jar client, every response checked against `openapi.yaml`): register → email job → logout → verify → login; forgot → reset → every device signed out; per-email lockout; CSRF/foreign origin/roles/suspended; seeded demo login. By hand: API + worker on the Compose stack, register → Mailpit email → link verifies; demo login; migration down/up
- **Decisions (developer, 2026-12-09):**
  - CSRF = allowed Origin/Referer + per-session token in `X-CSRF-Token` (response header, sent back on writes); requests with neither Origin nor Referer pass the origin check (non-browser clients) but still need the token when signed in
  - Auth emails are outbox jobs; the worker mints the token so the raw token is never in the outbox table
  - Verifying an email never signs in
  - Sessions: remembered = 30 days sliding idle, 90 days max; not remembered = browser-session cookie, 12 h idle
  - `/auth/me` signed out = 200 `data: null` (spec description fixed)
  - Failed logins limited per email (5 / 15 min) even with the right password afterwards; per-IP limit on all public auth writes
- **Follow-ups:**
  - `Retry-After` header on 429
  - Client IP from `RemoteAddr` only: trusted proxy / `X-Forwarded-For` before deploying behind a proxy
  - Per-email lockout lets anyone lock an account for 15 min (tradeoff; consider CAPTCHA after N failures)
  - CAPTCHA mock (API_SPEC §3) not wired into register yet
  - FE (INT-10): `credentials: "include"`, read `X-CSRF-Token` from responses and send it on writes, refetch `/auth/me` after verify, handle 422 (password rules) vs 400 (bad link)
  - Expired/used `auth_tokens` cleanup job
- **PR:** —

## 2026-12-09 · #9 Platform services

- **Branch:** feat/9-platform-services
- **Done:**
  - `internal/platform/crypto`: AES-256-GCM `Keyring` from `ENCRYPTION_KEYS` (`id:base64,…`) + `ENCRYPTION_ACTIVE_KEY`; `Encrypt(plaintext, aad)` → `Sealed{Ciphertext, Nonce, KeyID}` with a random 12-byte nonce, `Decrypt` by key id (rotation); associated data binds a ciphertext to its purpose and row; key material never in errors, `Sealed` prints no bytes
  - `internal/platform/storage` (minio-go): `PresignPut` / `PresignGet` signed for `STORAGE_PUBLIC_URL` (browser host) without a network call, `PublicObjectURL` (public-read listing photos), `Stat` (confirm uploads), `Put`, `Get`, `Remove`, `ErrNotFound`; only configured buckets and relative keys without dot segments; `/readyz` check `minio` (every bucket exists)
  - `internal/platform/mail`: SMTP sender on stdlib `net/smtp` (TLS none/starttls/tls, optional PLAIN auth, timeout from ctx + `SMTP_TIMEOUT`), MIME `multipart/alternative` text + HTML in quoted-printable, UTF-8 (Thai) subject, `Message-ID`, `Date` from the clock; refuses header injection; errors never contain the recipient; `Mask` for logs
  - `internal/integrations`: `Modes` from `INTEGRATION_<NAME>=mock|live` for the 10 providers in API_SPEC §3, logged at startup by the API and worker, `mock` refused in production, `live` refused until an adapter exists; `LoadFixture[T]` for `mock/fixtures/*.json` (strict); `devoutbox` (Redis list `dev:outbox`, newest first, capped by `DEV_OUTBOX_MAX`, expires after `DEV_OUTBOX_TTL`); `devapi` with `GET /v1/dev/outbox` (`meta.mock: true`), every `/v1/dev/*` 404 unless `DEV_ENDPOINTS_ENABLED` (refused in production)
  - API: connects to Redis on start (fail fast), builds the keyring and storage client (fail fast on bad config), `/readyz` = postgres + redis + minio. Worker: checks the SMTP config on start
  - Config + `.env.example`: `STORAGE_*` (endpoint, SSL, public URL, keys, region, URL TTLs; reuses the `STORAGE_BUCKET_*` Compose vars), `ENCRYPTION_KEYS`, `ENCRYPTION_ACTIVE_KEY`, `SMTP_*` (worker), `INTEGRATION_*`, `DEV_ENDPOINTS_ENABLED`, `DEV_OUTBOX_MAX`, `DEV_OUTBOX_TTL`; API needs `REDIS_URL` now. Compose: `api` gets `REDIS_URL` and `STORAGE_ENDPOINT=minio:9000`, `worker` gets `SMTP_HOST=mailpit`
  - `testinfra.StartMinIO`, `StartMailpit` (images checked against `compose.yaml`)
  - Bruno `dev/outbox`; docs: API_SPEC §3 (switch names, mock framework), ARCHITECTURE + CODE_RULES §14 (one keyring, associated data), CODE_RULES §1/§15 (new packages, fixtures, files, email)
- **API:** `/readyz` → ✅ (postgres, redis, minio), `GET /dev/outbox` → ✅
- **Tests:** unit: crypto round trip, fresh nonce, wrong AAD/tampered/unknown key/bad nonce fail, rotation, invalid keyrings never leak keys; storage presign offline on the public host, TTL, bad bucket/key/TTL, config errors without the secret; mail MIME parsed back (Thai subject, parts, QP, line length), validation and header injection, config errors without the password, `Mask`; modes validate/log, fixtures strict; dev routes (envelope, `X-Mock`, empty → `[]`, store error → 500 without details, disabled → 404); config defaults/invalid/production rules for API and worker; router dev routes on/off and 501 for unbuilt dev routes; API fails fast on bad keys/storage config; worker fails fast on bad SMTP. Integration (testcontainers): MinIO presigned upload → `Stat` → private bucket refuses anonymous read, presigned read works, tampered signature refused; put/get/remove, public-read URL, `ErrNotFound`; health check fails on a missing bucket or no server; Mailpit receives a Thai text + HTML email (read back through its API); unreachable SMTP fails within the timeout; dev outbox capped, newest first, TTL set, bad entries skipped. By hand: API on the Compose stack → `/readyz` ready with all three checks, `/v1/dev/outbox` returns a pushed entry with `X-Mock: true`, `/v1/dev/oauth/google` 501; worker starts and is ready with the new config; `task test`, `task test:int`, lint (with the integration tag) pass
- **Decisions:**
  - `minio-go/v7` for S3 (developer decision 2026-12-09): small, presign API, works with S3/R2 later
  - SMTP on stdlib `net/smtp`, no new dependency (developer decision)
  - One keyring for every encrypted field, `ENCRYPTION_KEYS` / `ENCRYPTION_ACTIVE_KEY`, replacing `CHAT_ENCRYPTION_*` in the docs; AAD `<module>.<field>:<row id>` is required (developer decision)
  - Dev outbox in a capped Redis list, not a table: SMS (API) and LINE (worker) are separate processes (developer decision)
  - Presigned URLs are signed for `STORAGE_PUBLIC_URL`, I/O goes to `STORAGE_ENDPOINT`: in Compose the API reaches `minio:9000` but browsers reach `localhost:9000`, and the signature covers the host
  - MinIO is a `/readyz` check, not a startup requirement (reads without files keep working); Redis is required at startup (sessions from BE-10)
  - SMTP is configured on the worker only (it sends notifications); `SMTP_TLS` defaults to `starttls`, `.env.example` sets `none` for Mailpit
  - `/v1/dev/*` enabled by `DEV_ENDPOINTS_ENABLED` (like `DOCS_ENABLED`), local and staging; unbuilt dev routes stay 501 when enabled
  - Production can't start yet: every provider is mock and production refuses mocks (NFR-09), as intended until live adapters exist
- **Follow-ups:**
  - Upload size/type limits: presigned PUT can't cap size; the confirm endpoints (BE-17, BE-25) must check `Stat` size and type, or switch to presigned POST policies with `content-length-range`
  - Production check that `ENCRYPTION_KEYS` isn't the `.env.example` key
  - `devoutbox` keeps phone numbers unmasked on staging (that's its purpose); keep staging data to test accounts
  - Worker storage client (invoices, exports, photo jobs) when its first job ships
  - API Docker image 34.1 → 47.3 MB (minio-go)
- **PR:** —

## 2026-12-04 · #8 Outbox, RabbitMQ consumers, scheduler, worker

- **Branch:** feat/8-outbox-worker (on top of feat/7-db-foundation)
- **Done:**
  - Migration `20261204090000_create_outbox.sql`: `outbox` (exchange `CHECK`, `delay_ms` only for `proptech.delayed`, partial index on unsent rows, index on `published_at`) and `processed_messages` (PK `(consumer, message_id)`), with `COMMENT ON`
  - `internal/platform/mq`: lean JSON `Message` (`id`, `type`, `occurredAt`, `data`) + `Payload` (`MessageType()`), type naming check, AMQP properties/headers; topology `Declare` (4 exchanges, durable quorum queues, per-queue retry binding `retry.<queue>` on `proptech.delayed`, `<queue>.dlq` on `proptech.dlx` with key `<queue>`, `x-dead-letter-exchange` safety net), `EventConsumer` / `JobConsumer`, `Validate`; `Dial` (named connection), `HealthCheck`; `Publisher` with publisher confirms; `Runner`: prefetch-many handlers per queue, idempotency through a `Processor`, handler timeout, panic → error, retry 5 s / 1 m / 10 m then DLQ, malformed body → DLQ, `x-request-id` carried into the handler's ctx and logs, graceful stop (buffered deliveries requeued, in-flight finish)
  - `internal/platform/outbox`: `Writer.Event / Job / Delayed` (refuses outside `TxManager.Do`: `ErrNoTx`; copies the request id), `Relay` (`FOR UPDATE SKIP LOCKED`, oldest first, confirmed publish, failure recorded on the row, next batch at once when full), `Inbox` (`processed_messages` insert + handler in one transaction), `Cleaner` + job consumers `outbox.cleanup`, `processed_messages.cleanup` (batched deletes)
  - `internal/platform/scheduler`: gocron wrapper (`Add` with 5- or 6-field cron, singleton runs, time zone), `RedisLocker` (`SET NX` + TTL, not released early), `PublishJob` (ticks publish directly, confirmed)
  - `internal/platform/redisx`: `Open` (password never in errors), `HealthCheck`
  - `cmd/worker`: config → Postgres + RabbitMQ + Redis (fail fast) → declare topology → relay + consumers + scheduler + health server (`WORKER_HTTP_ADDR`, `/healthz`, `/readyz` with postgres/rabbitmq/redis); exits when the RabbitMQ connection drops (container restarts); `worker healthcheck` subcommand for the distroless image; `time/tzdata` embedded
  - Config `config.LoadWorker()`: `WORKER_HTTP_ADDR`, `RABBITMQ_URL|PREFETCH|HANDLER_TIMEOUT|RETRY_DELAYS`, `REDIS_URL`, `OUTBOX_RELAY_INTERVAL|BATCH_SIZE|RETENTION_DAYS|CLEANUP_CRON`, `PROCESSED_MESSAGES_RETENTION_DAYS|CLEANUP_CRON`, `SCHEDULER_TIMEZONE|LOCK_TTL` (all in `.env.example`)
  - Compose `worker` service (profile `app`, healthcheck, `stop_grace_period: 40s`); Taskfile `worker`, `rabbitmq:image`, `build` builds both binaries, `test:int` builds the RabbitMQ image first; CI builds the worker image and the RabbitMQ image before the integration tests
  - `testinfra.StartRabbitMQ` (local plugin image), `StartRedis`; image names checked against `compose.yaml`
  - Docs: ARCHITECTURE (retry/DLQ routing by queue, 4 tries, safety net, platform jobs, worker process), CODE_RULES (§1 folders, §13 writing/consuming/scheduling), DATA_MODEL (`outbox`, `processed_messages` ✅)
- **API:** no endpoints
- **Tests:** unit: message encode/parse/type names, topology builders + validation, retry steps/headers/attempt parsing, writer needs a tx and a delay ≥ 1 ms, worker config defaults/overrides/invalid (no secrets in errors), scheduler add validation + `PublishJob`, worker fail-fast without DB, health server, healthcheck subcommand, cleanup jobs registered. Integration (testcontainers): RabbitMQ: event fan-out, duplicate id handled once, retry reaches only the failing queue, DLQ after 4 tries with `x-attempt`/`x-last-error`/request id, malformed body → DLQ, delayed job waits; Postgres: writer rolls back with the data and stores headers/delay, relay records a failure then publishes oldest first with properties, 3 concurrent relays send 300 rows once each, inbox once per consumer and rollback on error, handler outbox writes roll back with it, cleaner keeps unsent/recent rows; end to end writer → relay → RabbitMQ → runner + inbox; Redis lock one-per-run and expiry, two schedulers fire each tick once; worker binary with all three containers (`/readyz` ready, job consumed, clean stop). By hand: `task migrate` on the local DB, `docker compose --profile app up worker` healthy, queues/exchanges listed in RabbitMQ, an outbox row inserted with psql relayed and consumed (test rows removed)
- **Decisions:**
  - 3 retries (5 s, 1 m, 10 m) = 4 tries, then DLQ (docs said both "3 attempts" and three delays)
  - Retries and dead letters routed by queue name (`retry.<queue>`, dlx key `<queue>`), not by the original routing key, so an event's other consumers never see the retry (developer decision 2026-12-04)
  - Consumers run the handler inside the `processed_messages` transaction: exactly-once effects for DB work; handlers that call slow external services keep the transaction open for that time (fine for now; revisit for `photo.process`)
  - No reconnect loop: the worker exits on connection loss and Docker restarts it (same fail-fast rule as the API)
  - Scheduler lock is not released after the run: it expires after `SCHEDULER_LOCK_TTL` (30 s) so a second instance can't take the same tick
  - Message body parsing tolerates unknown fields (a new body field must not dead-letter messages); type is checked
  - New deps (developer-approved): `rabbitmq/amqp091-go`, `go-co-op/gocron/v2`, `redis/go-redis/v9`, testcontainers `modules/redis`; `golang.org/x/sync` (errgroup) is now direct
  - `events/` package from the CODE_RULES folder list replaced by `mq/` + `outbox/` + `scheduler/` + `redisx/`
  - API still needs no RabbitMQ or Redis: it only writes outbox rows
- **Follow-ups:**
  - OpenTelemetry `traceparent` header: not set yet (no tracer wired); add with tracing
  - Worker metrics (queue lag, outbox backlog, DLQ size) for Prometheus/Grafana
  - `golangci-lint` config still lacks `build-tags: [integration]` (lint run by hand with the tag: 0 issues)
  - A DLQ replay tool (`task dlq:replay -- <queue>`) instead of the management UI
- **PR:** —

## 2026-12-04 · #7 DB foundation

- **Branch:** feat/7-db-foundation
- **Done:**
  - `internal/platform/db`: `Open` (GORM over pgx; session `timezone=UTC`, `application_name=proptech-<app>`, pool from `DB_*`; SQL logged only when slow or failing, with placeholders, never values), `Close`, `HealthCheck` (`/readyz` → `postgres`), `TxManager.Do` + `Conn(ctx, base)` + `InTx`, `Migrator` (goose provider, Postgres advisory lock; `Up`/`Down`/`Reset`/`Status`/`HasPending`)
  - `db/migrations` embedded into the binaries; baseline migration `20261202090000_baseline.sql`: `postgis`, `pg_trgm`, `set_updated_at()` trigger function
  - `cmd/migrate` (`up | down | status | reset | create <name>`) and Taskfile `migrate`, `migrate:down`, `migrate:status`, `migrate:create -- <name>`, `migrate:reset`, `db:reset`; Compose `migrate` one-shot service (profile `app`), `api` waits for it
  - `internal/platform/clock` (`System`, `Fake` with `Set`/`Advance`), `internal/platform/ids` (`New` UUIDv7, `Seed` stable UUIDv5 per kind + FE id, strict `Parse`)
  - Seed: `internal/platform/seed` (runner: named seeders in order, one transaction, `-only`, refused in production; `Fixtures.Load`; generic `Upsert`), `cmd/seed` (refuses when migrations are pending), `task seed`. `scripts/seed_export.mts` + `task seed:export` write the FE mock data to `db/seed/fixtures/*.json` (committed): listings (176, detail DTOs incl. closed), pinned listings, projects, agents, stations, categories, ads, articles
  - API connects to Postgres on start (fails fast if unreachable) and `/readyz` checks it
  - Config: `DB_URL` (required), `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME`, `DB_CONN_MAX_IDLE_TIME`, `DB_SLOW_QUERY`; `config.LoadTool()` for the CLI tools (no HTTP/CORS vars needed)
  - `testinfra.StartDB(t)`: migrated PostGIS container for repository tests
  - `db/schema.sql`: the whole schema in one file (like Prisma's schema view). `task db:schema` (`scripts/db_schema.sh`) migrates a throwaway database created from `template0` and `pg_dump --schema-only`s it, stripping per-run lines; `task db:schema:check` + a CI step fail when it is stale
  - CI builds the migrate image too
  - `docs/DATA_MODEL.md`: every table and field (68 tables, 12 modules + platform), from the FE types, with Mermaid diagrams and 12 design decisions, reviewed module by module with the developer on 2026-12-04 before any migration; docs only, each module issue migrates its part
- **API:** `/readyz` stays 🟡 (`postgres` check done; Redis, MinIO to come)
- **Tests:** unit: config (DB defaults, invalid values, `postgres`/`postgresql` scheme, `LoadTool`), clock, ids (v7, pinned seed id, strict parse), db (password never in errors, `Conn` with/without tx, nested `Do`), seed (order, `-only`, unknown name, production refused, first error stops, bad registrations, fixture loading and path checks), every fixture file is valid JSON with unique ids, migrate/seed arg parsing, `reset` refused outside local, API fails fast without DB, `/readyz` reports a failing check. Integration (testcontainers): session settings, health check, migrate up/idempotent/status/reset/down, 3 concurrent `Up` serialised by the lock, `TxManager` commit/rollback/panic/nested/duplicate key → `gorm.ErrDuplicatedKey`, `set_updated_at` bumps raw updates and keeps app-set values, seed re-run updates in place, fixture change applied, failing seeder rolls back the run, 1 000-row upsert, `migrate` and `seed` commands. By hand: `task migrate`, `migrate:status`, `seed` on the Compose stack; `/readyz` 200 → 503 with Postgres stopped → 200 again; `docker compose --profile app up` runs `migrate` (exit 0) then `api` (healthy); export runs twice with identical output; `task db:schema` twice gives the same file (~4 s)
- **Decisions:**
  - BE-07 is tooling only: no business tables. Each module issue adds its own tables + seeder from the FE DTOs
  - Seed data = JSON exported from the FE mocks (DTO shapes = contract), committed; FE ids (`p-1001`) map to stable UUIDv5 via `ids.Seed`, so seeds are re-runnable
  - `pgx` + `gorm.io/driver/postgres`, `pressly/goose/v3` (provider API, advisory lock), `google/uuid` now direct (all already chosen in PROJECT_OVERVIEW)
  - Nested `TxManager.Do` joins the outer transaction instead of a savepoint: one service call = one unit
  - GORM `SkipDefaultTransaction` (writes outside `Do` are single statements) and `TranslateError`
  - GORM fills empty `created_at`/`updated_at` with UTC truncated to µs; services that need testable time set them from `clock.Clock`
  - Down migration keeps the extensions: the PostGIS image installs `postgis` + `postgis_topology` on init, so they may predate us and can't be dropped
  - `migrate reset` and `db:reset` only on `APP_ENV=local`; seeding refused in production
  - Data model decisions (DATA_MODEL.md → Decisions): one listing row for sale + rent; no cross-module foreign keys; append-only tables without `updated_at`; enquiry = lead with channel `form`; no agency tables yet; `listing_search` read model; separate `admin_users`. From the 2026-12-04 review: rule values (limits, timers, retention, VAT, refund threshold) from env with defaults, DB settings only where an admin screen edits them (`promo_settings`); `listings.area` always m², `land_size` always ตร.ว.; `threads.buyer_id` + unique index against duplicate threads; `audit_log` UPDATE/DELETE blocked by a trigger; `402 insufficient_credit` confirmed
  - Schema source of truth stays the goose migrations; `db/schema.sql` is generated from them for reading and review (no hand-written ERD that can drift, no switch to a declarative schema tool)
  - The export script is `.mts` and runs with `npx tsx@4.23.15` (pinned): no package.json or new dependency in this repo
- **Follow-ups:**
  - proptech-web: add `form` to `LeadChannel` for enquiry-form leads (data model decision 4)
  - `golangci-lint` config has no `build-tags: [integration]`, so `task lint` skips integration test files (checked by hand: 0 issues). Add it in a chore
  - `seed:export` needs the FE repo next to this one, so CI can't check the fixtures are current; consider a check in proptech-web CI
  - API image 15.5 → 34.1 MB (`docker images`, GORM + pgx); migrate image 24.4 MB
  - API does not check for pending migrations on start; consider warning on `/readyz` once tables exist
  - Each module issue adds the env vars its tables need (e.g. `LISTING_TTL_DAYS`, `REPORT_AUTO_HIDE`, `VAT_RATE_BPS`, retention days) to config + `.env.example`; full list in DATA_MODEL.md
- **PR:** —

## 2026-12-01 · #6 Codegen, Swagger UI, Bruno

- **Branch:** feat/6-codegen-docs (on top of feat/5-openapi)
- **Done:**
  - `task gen` (`scripts/gen.sh`): Go types → `internal/gen/apitypes/types.gen.go` (oapi-codegen v2.9.0, pinned as a `go tool` in go.mod; models only), TS types → `api/openapi.d.ts` (openapi-typescript 7.13.0 via npx). `task gen:check` + a CI step fail when the committed output differs
  - Swagger UI at `/docs` (swagger-ui-dist 5.36.0 vendored into the binary by `scripts/update_swagger_ui.sh`, npm integrity verified) and the spec at `/v1/openapi.yaml`; strict CSP (no inline script), `nosniff`; `DOCS_ENABLED` (default false, refused in production); disabled → 404
  - Bruno: `bruno/` collection, `environments/local.bru` (`rootUrl`, `baseUrl`), `system/` requests (liveness, readiness, spec, docs, envelope 404 example); `task bruno` runs it
- **API:** `/healthz`, `/openapi.yaml`, `/docs` → ✅ (`/readyz` stays 🟡 until its checks exist)
- **Tests:** apidocs (page, assets, content types, CSP, no inline script, spec bytes, disabled → 404, no path traversal); config (`DOCS_ENABLED` default off, refused in production); router (docs on/off). Checked by hand: generated TS passes `tsc --strict`; generation is deterministic; Swagger UI renders every tag in headless Chrome under the CSP; Bruno 5/5 requests, 12/12 assertions; Docker image 6 MB
- **Decisions:**
  - Codegen makes **models only**, no generated server interface: routes stay per module (CODE_RULES §2) and `apispec` keeps answering 501 for unbuilt operations
  - JSON `number` → Go `float64` (oapi-codegen default `float32` loses precision on satang prices)
  - Inline `Poster.kind` enum named `PosterAccountKind` (`x-go-type-name`) to avoid a clash with `PosterKind`
  - Swagger UI vendored, not loaded from a CDN: works offline, strict CSP, pinned and checksummed
  - TS types are generated in this repo; the FE consumes `api/openapi.d.ts`
- **Follow-ups:**
  - FE: switch `src/types/api.ts` to the generated `api/openapi.d.ts` (copy or `gen` script in proptech-web), after #45
  - Spec fields typed `number` that are integers (satang, counts) → `integer`, per module as each is built
  - Bruno requests per module as endpoints ship (CODE_RULES §17)
- **PR:** —

## 2026-12-01 · #5 OpenAPI spec from FE contract

- **Branch:** feat/5-openapi (on top of feat/4-http-foundation)
- **Done:**
  - `api/openapi.yaml` (OpenAPI 3.1): 156 operations, 196 schemas, 27 tags. Envelope on every operation (except probes, metrics, docs, spec, WebSocket, payment webhook); shared error responses; `session` / `adminSession` cookie and `paymentSignature` schemes; `x-roles` for seller/admin routes; `Idempotency-Key` on create order, pay, refund, publish, viewing request
  - Schemas imported once from `proptech-web/src/types/api.ts` with `ts-json-schema-generator` 2.10.0 (npx, scratch only, no new dependency in either repo), then mapped per endpoint from the FE client (`endpoints.ts`, `admin.ts`): FE `{ data, meta, …extras }` → envelope `data` + `meta.pagination` + extra meta fields; `204` → `200` with `data: null`; page lists use `pageSize` with the FE's per-endpoint default/max
  - `api` package embeds the spec; `internal/platform/apispec` loads + validates it (kin-openapi v0.153.0) and registers **501 `not_implemented`** for every operation without a handler (startup logs `operations=156 not_implemented=154`)
  - `apperr.NotImplemented` (501), `apperr.InsufficientCredit` (402); 501 is logged at INFO, not ERROR
  - API_SPEC: §4.16 Admin rebuilt from the FE admin mocks (+8 BE-only rows marked **new**), `POST /me/listings/:id/photos` added, error codes 402/501, extra `meta` fields rule, totals 156
- **API:** none built; all 154 non-probe operations answer 501
- **Tests:** spec loads and validates; every operation has id, summary, tag; full paths with server prefixes; **API_SPEC.md and openapi.yaml list the same 156 endpoints** (test fails if they drift); unbuilt operations → 501 envelope, built routes untouched, unknown → 404; router test; checked by hand: all 133 FE mock routes are in the spec, Redocly lint clean (2 expected warnings: `/ws` has no 2xx, `NotImplemented` response unused)
- **Decisions:**
  - Schemas generated once from the FE types; from now on `api/openapi.yaml` is edited by hand and is the source of truth
  - FE admin mocks are the admin contract; BE-only extras kept and marked **new** (FE to mock them)
  - Fields next to `data` in FE responses go into `meta` under the same names
  - `402 insufficient_credit` (FE uses 402) and `501 not_implemented` added to the error codes
  - Request bodies don't set `additionalProperties: false` (unknown fields ignored, BE-04)
  - Cookie names (`session`, `admin_session`) are placeholders until BE-10 / BE-28
- **Follow-ups:**
  - FE: web #45 got the `meta` extras rule, 402/501, `204 → 200 data:null`; web #69 mocks the 8 BE-only admin endpoints
  - API_SPEC says cursor paging for notifications and thread messages, but the FE lists them without paging today; the spec follows the FE. Decide in BE-19/BE-27
  - Draft shapes for `/geo/*` and Google Calendar until the FE mocks them (web #44)
  - Codegen (Go server types, TS for the FE), Swagger UI `/docs`, `/v1/openapi.yaml`: BE-06
  - Contract tests (responses validated against the spec) when the first module ships
- **PR:** —

## 2026-12-01 · #4 HTTP foundation

- **Branch:** feat/4-http-foundation
- **Done:**
  - `apperr`: typed `*Error` (status, code, Thai message, fields, cause for logs only) with constructors for every code in API_SPEC §1
  - `httpx`: envelope `{success, data, error, meta}`; `OK`, `Created`, `Accepted`, `List` (nil → `[]`), `Error` (one place maps errors → HTTP; unknown → 500 `internal`, logged with `request_id`), `NotFound` / `MethodNotAllowed` router handlers; `Decode` (one JSON object, unknown fields ignored, then `validate` tags) and `Validate` for query structs, Thai messages keyed by JSON path (`address.city`, `photos[1].url`); `ParsePage` / `NewPagePagination` (`?page=&pageSize=`, per-endpoint `PageRule`), `ParseCursor` (`?cursor=&limit=`)
  - `integrations`: `WithMockTracking` / `MarkMock` / `UsedMock`; `httpx` sets `meta.mock` and `X-Mock: true`
  - `middleware`: `RequestID` (keeps a safe incoming id, else `req_<16 hex>`), `Logger` (request-scoped logger in ctx, one line per request, never the query string, 5xx at ERROR, probes at DEBUG), `Recover` (500 envelope, stack in log), `CORS` (exact origins from env, credentials, preflight 204), `BodyLimit` (413), `MockTracking`
  - Router: chain wired in `cmd/api`; 404/405 return the envelope
  - Config: `CORS_ALLOWED_ORIGINS` (required), `CORS_MAX_AGE`, `HTTP_MAX_BODY_BYTES`
- **API:** none (foundation). Error codes `405 method_not_allowed`, `413 payload_too_large` added to API_SPEC §1
- **Tests:** unit tests for every package (envelope JSON exact, mock flag, validation messages and field paths, bad bodies, pagination bounds, request id sanitising, log fields and levels, no query string or internals leaked, panic → 500, CORS allowed/denied/preflight/bad config, body limit by length and streamed); router tests; binary smoke-tested with curl
- **Decisions:**
  - Request param `pageSize` (API_SPEC), not the FE's current `limit`; FE renames it in web #45. Endpoints set their own default/max to match the FE constants
  - Body over the limit → `413 payload_too_large`; unknown → 404 / wrong method → `405 method_not_allowed` (both new codes)
  - Unknown JSON fields are ignored, not rejected
  - Middleware order: `Logger` moved outside `Recover` (CODE_RULES §8 updated) so panics show as 500 in the access log
  - CORS written in-house (small, tested) instead of adding a dependency; added `go-playground/validator/v10` (already in CODE_RULES)
- **Follow-ups:**
  - Rate limit (Redis), session, CSRF, RequireAuth/RequireRole middleware: BE-10
  - OpenTelemetry tracing in `Logger` (`trace_id` in logs) once the OTel SDK is wired
  - Error code in the access log line (today only status)
- **PR:** —

## 2026-12-01 · #3 CI (GitHub Actions)

- **Branch:** feat/3-ci
- **Done:** `.github/workflows/ci.yml` on every PR and push to `main`, 4 parallel jobs:
  - **Lint:** `go mod tidy` leaves no diff, `golangci-lint` v2.15.0 (pinned)
  - **Unit tests:** `go test -race` with coverage total in the job summary
  - **Integration tests:** `go test -race -tags integration` (Docker on the runner, testcontainers); optional Docker Hub login when `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN` secrets exist
  - **Docker build:** API image and RabbitMQ image (plugin checksum verified), GHA layer cache, no push; `compose.yaml` validated with `.env.example`
  - `internal/platform/testinfra`: `StartPostgres(t)` runs the same PostGIS image as Compose (DSN + `Exec` via psql), reused by repository tests from BE-07
  - `task ci` runs the same checks locally
- **API:** none
- **Tests:** integration test starts PostGIS and checks PostGIS 3.6 and `pg_trgm`; unit test fails if `testinfra.PostgresImage` drifts from `compose.yaml`. Workflow checked with `actionlint`; every CI step run locally and passing
- **Decisions:**
  - Actions pinned to commit SHAs (tag in a comment), `permissions: contents: read`, runs on the same ref cancel each other
  - New platform package `testinfra` (test helpers only)
- **Follow-ups:**
  - Add `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` repo secrets (read-only token) so CI isn't hit by the anonymous pull limit
  - Branch protection on `main`: require the 4 CI checks before merge
  - Dependabot for GitHub Actions and Go modules (keeps the SHA pins fresh)
  - `task gen` diff check once codegen exists (BE-06)
  - Add `health` and `testinfra` to the CODE_RULES §1 platform list
- **PR:** —

## 2026-12-01 · #2 Docker Compose stack

- **Branch:** feat/2-docker-compose
- **Done:** `compose.yaml` (project `proptech`, ports on 127.0.0.1, all values from `.env`):
  - Data: Postgres 18 + PostGIS 3.6 (`imresamu/postgis`, multi-arch), Redis 8.6 (password, AOF), RabbitMQ 4.2.9 + `rabbitmq_delayed_message_exchange` 4.2.0 + `rabbitmq_prometheus` (`deploy/rabbitmq/Dockerfile`, plugin pinned by sha256), MinIO with buckets `listing-photos` (public-read), `kyc-documents`, `invoices`, `data-exports`, `chat-attachments` (private), Mailpit
  - Observability: OTel Collector 0.166 (OTLP in → Tempo traces, Loki logs, Prometheus metrics), Prometheus 3.16, Loki 3.7, Tempo 2.10, Grafana 13.2 (data sources provisioned and linked trace ↔ logs)
  - `api` service under profile `app` (`task up:app`)
  - Tasks: `up`, `up:app`, `down`, `reset` (asks before deleting volumes), `ps`, `logs`, `stack:check`
- **API:** none
- **Tests:** `scripts/stack_check.sh` (`task stack:check`), 24 checks: Postgres + PostGIS/pg_trgm, Redis auth, RabbitMQ delayed exchange can be declared, all buckets exist and their access policy, Mailpit, collector accepts OTLP, Loki/Tempo/Prometheus/Grafana ready, data sources provisioned. Also checked by hand: a trace sent via OTLP shows up in Tempo, a log line in Loki; API image builds and serves `/healthz` and `/readyz` in the stack. Timing (images cached): `task up` ≈ 10 s, with all checks ≈ 45 s
- **Decisions:**
  - **MinIO:** MinIO stopped publishing images (`minio/minio`, `quay.io/minio` gone). Using the last Bitnami build, `bitnamilegacy/minio:2025.7.23`, frozen; local only, the code uses the S3 API so a swap is cheap
  - **PostGIS image:** `imresamu/postgis` (multi-arch build by a docker-postgis maintainer); the official image is amd64 only and runs emulated on Apple Silicon
  - Postgres 18 mounts `/var/lib/postgresql` (18+ images store data in a per-major subfolder)
  - Infra runs in Compose, the API runs on the host (`task dev`) for live reload; `task up:app` runs it in a container
  - MinIO healthcheck also checks PID 1: Bitnami creates buckets on a temporary server first, so `live` alone turned healthy too early
  - Loki, Tempo and the collector are distroless (no healthcheck possible); `stack_check.sh` retries their HTTP checks for 30 s
  - Extensions (`postgis`, `pg_trgm`) are only checked as available; they are created by migrations (BE-07)
- **Follow-ups:**
  - Docker Hub limits anonymous pulls to 100 per hour per IP; sign in to Docker Hub (needed for CI too, BE-03)
  - Prometheus scrape job for the API's `/metrics` once it exists
  - App config for DB, Redis, RabbitMQ, MinIO, SMTP and OTel endpoints comes with BE-07/08/09; the Compose vars in `.env.example` are named so the app can reuse them
  - BE-01's "Docker image build not verified" is now done (built and run via `task up:app`)
- **PR:** —

## 2026-12-01 · #1 Repo scaffold

- **Branch:** feat/1-repo-scaffold
- **Done:** Go module `github.com/kittiBank/proptech-api`; folders per CODE_RULES (`.gitkeep` in empty ones); `config.Load()` (`caarlos0/env`, fail fast, validates enums and timeouts); `logger` (`slog` JSON/text, `From(ctx)`/`WithLogger`); chi server in `cmd/api` with graceful shutdown on SIGTERM; `/healthz` and `/readyz` (`internal/platform/health`, pluggable `Checker`s run in parallel with `READINESS_TIMEOUT`); Taskfile (`run`, `dev`, `build`, `test`, `test:int`, `lint`, `fmt`, `cover`, `docker:build`); `.env.example`; `.golangci.yml` (v2); `.air.toml`; multi-stage Dockerfile (distroless, non-root, `CMD` build arg)
- **API:** `/healthz`, `/readyz` → 🟡 (OpenAPI + Bruno in BE-05/06; readiness checks added with their clients)
- **Tests:** config defaults/overrides/invalid values; logger level, format, ctx fallback; health live, ready (none/ok/fail/timeout, no error details leaked); router routes; server serves and shuts down cleanly; listen error
- **Decisions:**
  - `/healthz` never checks dependencies (a DB outage must not restart healthy API containers); `/readyz` returns only `ok`/`fail` per check, details go to the log
  - Health lives in `internal/platform/health` (new platform package, not in the CODE_RULES list)
  - `.env` is loaded by the Taskfile (`dotenv`), not by the app: no extra dependency, and containers get env from Compose
- **Follow-ups:**
  - Tools to install locally: `brew install go-task golangci-lint` and `go install github.com/air-verse/air@latest`
  - Docker image build not verified (daemon was not running); verify with `task docker:build` (BE-02/BE-03)
  - `cmd/worker` and `cmd/migrate` not created yet (BE-08, BE-07)
  - Add `health` to the CODE_RULES §1 platform list
- **PR:** —

## 2026-11-27 · Issues opened

- **proptech-api:** #1–#31 = BE-01 … BE-31 (issue number = BE number). #1–#9 init (no logic), #10–#30 modules, #31 hardening
- **proptech-web:** #47 = INT-00 (connect FE to API); #48–#68 = INT-10 … INT-30 (web issue = INT number + 38). Each INT pairs with the BE issue of the same number
- **Flow:** finish an endpoint in BE-xx (tests, OpenAPI, Bruno, ✅) → flip it to `live` in INT-xx right away
- **FE prerequisites:** web #45 (envelope), #40 (mock/live registry), #44 (new endpoint mocks), #38 (edit listing)

## 2026-11-27 · Lean message format, outbox details

- **Branch:** — (docs only)
- **Decisions:** message body reduced to `id`, `type`, `occurredAt`, `data`; request id, trace, attempt and delay moved to AMQP headers; `data` is thin (ids + needed fields); breaking changes use a new type (`.v2`) instead of a `version` field
- **Docs:** ARCHITECTURE explains the outbox pattern, table schema, when to use it (always for data changes; direct publish only for retries and scheduler), plus delayed job, job, multi-consumer and retry examples

## 2026-11-27 · RabbitMQ, chat encryption, API docs, Bruno

- **Branch:** — (docs only)
- **Decisions:**
  - Worker uses **RabbitMQ** instead of River: outbox relay → exchanges `proptech.events` (topic), `proptech.jobs` (direct), `proptech.delayed` (delayed-message plugin), `proptech.dlx`; one JSON message envelope; idempotent consumers; retries 5 s / 1 min / 10 min then DLQ; scheduler `gocron` + Redis lock
  - Chat bodies encrypted with **AES-256-GCM** before saving; admins read only reported threads via `GET /admin/reports/:id/messages` (audit-logged)
  - **Swagger UI** at `/docs` from `api/openapi.yaml` (local/staging)
  - **Bruno** instead of Postman; collection in `bruno/`
- **API:** +3 endpoints (admin reported-thread messages, `/openapi.yaml`, `/docs`), 152 total

## 2026-11-27 · Decisions after doc review

- **Branch:** — (docs only)
- **Decisions:** GORM confirmed; enums = Go typed strings + DB `CHECK`; admin endpoints stay a draft until the FE admin UX/UI is built; FE adds the new endpoints as mocks first
- **API:** added `DELETE /me/integrations/google-calendar` (149 endpoints total)
- **Follow-ups:** proptech-web #44 (new endpoints as mocks), #45 (response envelope), #38 updated with the edit-listing endpoints

## 2026-11-27 · Project docs

- **Branch:** — (docs only, before init)
- **Done:** split the draft spec into `CLAUDE.md`, `PROJECT_OVERVIEW.md`, `ARCHITECTURE.md`, `API_SPEC.md`, `CODE_RULES.md`, `DEVLOG.md`
- **API:** 148 endpoints listed (95 from FE mocks, 46 new, 7 system/dev); none built
- **Decisions:** modular monolith; Go + chi + GORM + goose + River; Postgres search; Docker Compose only; all third parties mocked; one response envelope with `meta.mock`
- **Follow-ups:**
  - FE (proptech-web #45): switch the API client and MSW helpers to the `{ success, data, error, meta }` envelope before integration
  - Next: phase 0 init issue
