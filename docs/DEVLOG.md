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
