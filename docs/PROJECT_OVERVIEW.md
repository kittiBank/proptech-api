# Project overview and requirements

## What it is

**proptech-api** is the backend for **PropertyHub**, a Thai real-estate marketplace (buy, rent, new projects) with a public site, a lister workspace and an admin back office.

| | |
| --- | --- |
| Frontend | [proptech-web](https://github.com/kittiBank/proptech-web): Next.js, all pages built on MSW mocks. The admin UI is in the same repo, served on its own subdomain |
| Contract | `proptech-web/src/types/api.ts` + `src/mocks/handlers.ts` (95 endpoints today) |
| Design | Design canvas; board IDs (A1, C12…) in `proptech-web/docs/design-handoff.md` |

### Goals

- Serve every endpoint the FE uses, so the FE moves from mock to live one endpoint at a time.
- Run fully on a laptop with Docker Compose, on a production-like stack.
- Learn backend architecture: module boundaries, events, jobs, realtime, payments, security.

### Users and roles

| Role | Can |
| --- | --- |
| Visitor | search, view listings, projects, agents, articles |
| `buyer` | favorites, saved searches, compare, chat, request viewings, report listings |
| `owner` | everything a buyer can + post listings (2 free), manage leads |
| `agent` | owner features + packages, promotions; must pass KYC to publish |
| `agency_admin` | manage the agency's agents and listings |
| Admin roles | `moderator`, `kyc_reviewer`, `finance`, `revenue`, `editor`, `super_admin` |

---

## Tech stack

| Area | Choice |
| --- | --- |
| Language | Go (latest stable) |
| HTTP | `chi` router on `net/http` |
| Contract | OpenAPI 3.1 (`api/openapi.yaml`) + `oapi-codegen` → Go server types, TS types for the FE |
| Database | PostgreSQL 16+ with PostGIS |
| ORM | GORM; SQL migrations with `goose` (no AutoMigrate) |
| Messaging / jobs | RabbitMQ (`amqp091-go`), JSON messages, outbox relay, delayed-message plugin; scheduler `gocron` + Redis lock |
| Cache, sessions, pub/sub, rate limit | Redis 7 |
| Files | MinIO (S3 API) |
| Search | Postgres full-text + `pg_trgm` + PostGIS |
| Realtime | WebSocket (`coder/websocket`) + Redis pub/sub |
| Email | SMTP to Mailpit (local) |
| Observability | `log/slog`, OpenTelemetry, Prometheus, Grafana, Loki, Tempo |
| Tests | `testing`, `testify`, `testcontainers-go` |
| API docs | Swagger UI at `/docs` from `api/openapi.yaml` |
| API client | Bruno collection in `bruno/` (instead of Postman) |
| Chat encryption | AES-256-GCM in the app before saving |
| Tooling | Docker Compose, Taskfile, `air`, `golangci-lint`, GitHub Actions |

---

## Functional requirements

| ID | Area | Requirement | FE boards |
| --- | --- | --- | --- |
| FR-01 | Auth | Register and log in with email + password, Google or LINE; verify email; reset password | B1–B6 |
| FR-02 | Account | Profile, phone verification (OTP), linked accounts, sessions, notification settings, PDPA export and delete | B7, B20 |
| FR-03 | Catalog | Listing detail, nearby listings, projects, agents, stations and categories | A5–A9 |
| FR-04 | Search | Filter by mode, keyword, type, station, price, beds, area, map bounds; sort; paginate | A1–A4, D11 |
| FR-05 | Saved | Favorites with price-drop and closed states, compare up to 3, saved searches with alerts | B8–B13, B9 |
| FR-06 | Posting | 5-step draft wizard, photo upload, submit for review, edit and resubmit, listing quota | C1–C7 |
| FR-07 | Seller workspace | Overview KPIs, my listings with bulk actions, leads | C8–C11 |
| FR-08 | Messaging | Threads per listing, realtime messages, unread counts | B14–B16 |
| FR-09 | Viewings | **Buyer** requests a slot; lister confirms, counter-proposes or declines; expires after 24 h; lister availability | B17, B18, C10 |
| FR-10 | Billing | Packages, orders, PromptPay and card payments (mocked), credits, coupons, invoices with VAT, refunds | C12, C13, C15 |
| FR-11 | Promotions | Bump, auto-bump, featured, homepage pin (24 slots/day); start only after the listing is published | C5, C14 |
| FR-12 | KYC | Agent ID + selfie verification; agents publish only when approved | C16 |
| FR-13 | Trust | Report listings; auto-hide at 3 reports | D6 |
| FR-14 | Content | Articles, ads, help, legal pages | D1–D5 |
| FR-15 | Notifications | In-app, email, LINE; per-topic preferences; saved-search digests; price drops | B19 |
| FR-16 | Admin | Moderation queue, reports, KYC review, users, revenue and refunds, promo slots, CMS, roles and audit log | E1–E11 |

---

## Non-functional requirements

| ID | Area | Requirement |
| --- | --- | --- |
| NFR-01 | Scale | 10k+ registered users, a few hundred concurrent; stateless API and worker, ready for more instances |
| NFR-02 | Performance | p95 < 200 ms reads, < 400 ms writes (seeded data, local); search p95 < 200 ms on 100k listings |
| NFR-03 | Security | OWASP ASVS L1 baseline; argon2id; httpOnly session cookies; CSRF; rate limits; admin 2FA |
| NFR-04 | Privacy (PDPA) | Consent records, data export, account deletion, retention below; chat encrypted at rest (AES-256-GCM), admins read only reported threads via API, audit-logged |
| NFR-05 | Reliability | Outbox → RabbitMQ with publisher confirms; idempotent consumers, webhooks and jobs; retries + DLQ; payment reconciliation |
| NFR-06 | Observability | Traces, metrics, structured logs, health and readiness checks |
| NFR-07 | Dev experience | `task up` to a running stack in < 2 min; seed data matches the FE mocks |
| NFR-08 | Quality | Tests first; unit + integration + contract tests in CI |
| NFR-09 | Integrations | All third parties mocked behind adapters; production refuses to start with a mock |

### Data retention (proposed; legal review before launch)

| Data | Keep | Then |
| --- | --- | --- |
| Chat | 1 year after the last message (held while a related report is open) | delete |
| KYC files | 90 days after the review decision | delete files; keep result + masked ID |
| KYC record | while the account is active + 1 year | delete |
| Closed account | 30-day grace period | anonymise (keep orders, invoices) |
| Orders, invoices | 5 years | archive, then delete |
| Audit log, reports | 2 years | delete |

---

## Roadmap (→ GitHub issues)

| Phase | Scope |
| --- | --- |
| 0 | Init: Go module, layout, Taskfile, Compose (incl. RabbitMQ), CI, config, logging, health, response envelope, Swagger UI, Bruno collection |
| 1 | OpenAPI from the FE contract + codegen (Go + TS) |
| 2 | Schema v1, migrations, seed from FE mocks |
| 3 | Auth, sessions, OAuth mock, RBAC, OTP mock |
| 4 | Catalog + search (FE A pages go live) |
| 5 | Favorites, compare, saved searches |
| 6 | Posting, uploads, image jobs, edit listing, moderation queue |
| 7 | Messaging + WebSocket |
| 8 | Viewings, availability, expiry, leads |
| 9 | Billing (mock gateway, webhooks, invoices, credits, refunds), promotions, pin slots |
| 10 | KYC, reports, audit log, admin endpoints |
| 11 | Notifications: preferences, email, LINE, digests |
| 12 | Dashboards, k6 load test, security pass, PDPA jobs |

## Out of scope (for now)

- Real third-party integrations (payments, OAuth, SMS, LINE, KYC, maps): mocked, see `API_SPEC.md` §3.
- Microservices, Kubernetes, multi-region.
- Native mobile apps.

## Decisions

| Topic | Decision |
| --- | --- |
| Scale | 10k+ users |
| Admin UI | in `proptech-web`, own subdomain |
| Search | Postgres (no Meilisearch yet) |
| Runtime | Docker Compose only |
| Third parties | all mocked (OAuth, payments, SMS…) |
| Response | one envelope `{ success, data, error, meta }` with `meta.mock` |
| Data access | GORM + SQL migrations (`goose`), no AutoMigrate |
| Worker / messaging | RabbitMQ with JSON message envelope (replaces River) |
| Chat | AES-256-GCM before saving; admins read only reported threads via API |
| API docs / client | Swagger UI + Bruno |
| Enums | typed strings in Go + `CHECK` constraint in the DB |
| Admin endpoints | FE admin mocks (web #24–#26) are the contract; BE-only extras (reported chat, KYC document URL, CSV export, refunds list, role edit, report/KYC detail, CMS delete) until the FE mocks them |
| Contract | `api/openapi.yaml` (OpenAPI 3.1) is the source of truth from BE-05; imported once from the FE types, then edited by hand; FE types generated from it (BE-06) |
| Envelope `meta` | may carry endpoint context under the FE's names (`counts`, `totals`, `platformTotal`, `months`, `queue`, `nextId`) |
| Endpoints missing in FE | FE adds them as mocks first (web issues linked in API_SPEC) |
