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
