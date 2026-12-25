# API spec

Every endpoint the backend will serve, grouped by module, with build status.
The FE contract (`proptech-web/src/types/api.ts`, `src/mocks/handlers.ts`) is the source of truth for request and response bodies. `api/openapi.yaml` is generated from it in phase 1.

**Status legend:** ⬜ todo · 🟡 in progress · ✅ done (tests pass, FE can switch to live)
**Mock column:** `mock` = the endpoint calls a third-party adapter that is mocked today, so its response has `meta.mock: true`. `—` = our own data only.
**Auth column:** `public` · `user` (any logged-in role) · `seller` (owner/agent) · `admin:<role>`

> GitHub doesn't render checkboxes inside tables, so status uses ⬜ / 🟡 / ✅. Update the row when you finish an endpoint.

---

## 1. Response format

**One envelope for every method and every status.** The FE has one parser.

```ts
type ApiResponse<T> = {
  success: boolean;
  data: T | null;           // object or array; null on error or when nothing to return
  error: ApiError | null;   // null on success
  meta: {
    requestId: string;      // same as X-Request-Id header
    mock: boolean;          // true if any part came from a mocked third party
    pagination?: PagePagination | CursorPagination;
  };
};
type ApiError = { code: string; message: string; fields?: Record<string, string> };
type PagePagination = { page: number; pageSize: number; total: number; totalPages: number };
type CursorPagination = { nextCursor: string | null; limit: number };
```

### Examples

```jsonc
// 200 GET one
{ "success": true, "data": { "id": "01J…", "slug": "2br-emquartier", "price": 920000000 },
  "error": null, "meta": { "requestId": "req_7f3a", "mock": false } }

// 200 GET list
{ "success": true, "data": [ { "id": "01J…" } ], "error": null,
  "meta": { "requestId": "req_81c2", "mock": false,
            "pagination": { "page": 1, "pageSize": 40, "total": 286, "totalPages": 8 } } }

// 200 POST /me/orders/:id/pay (mock gateway)
{ "success": true, "data": { "orderId": "…", "status": "pending", "promptPayQr": "…" },
  "error": null, "meta": { "requestId": "req_a11b", "mock": true } }

// 422 error
{ "success": false, "data": null,
  "error": { "code": "validation_failed", "message": "กรอกข้อมูลไม่ครบ",
             "fields": { "price": "ราคาต้องมากกว่า 0" } },
  "meta": { "requestId": "req_91d0", "mock": false } }
```

### Same envelope, different status per method

| Method | Status | `data` |
| --- | --- | --- |
| `GET` one | 200 | object |
| `GET` list | 200 | array + `meta.pagination` |
| `POST` create | 201 | created object |
| `POST` action (`/pay`, `/publish`, `/read`) | 200 | updated object |
| `POST` async (`/data-export`) | 202 | `{ "jobId": "…" }` |
| `PUT` / `PATCH` | 200 | updated object |
| `DELETE` | 200 | `null` (not 204, so the body is never empty) |

### Error codes

| HTTP | `error.code` |
| --- | --- |
| 400 | `bad_request` |
| 401 | `unauthenticated` |
| 402 | `insufficient_credit` (pay or promote with too little credit) |
| 403 | `forbidden`, `kyc_required`, `quota_exceeded` |
| 404 | `not_found` |
| 405 | `method_not_allowed` |
| 409 | `conflict`, `slot_taken`, `already_paid` |
| 410 | `gone` (a closed listing also sends `data`: the only error that does) |
| 413 | `payload_too_large` (body over `HTTP_MAX_BODY_BYTES`) |
| 422 | `validation_failed` |
| 429 | `rate_limited` |
| 502 | `upstream_failed` |
| 500 | `internal` |
| 501 | `not_implemented` (in `api/openapi.yaml` but not built yet) |

### Extra `meta` fields

`meta` may carry context for one endpoint next to `pagination`, under the FE's names: tab `counts` (projects, seller listings, moderation, reports, KYC), seller `totals`, admin users `platformTotal`, revenue `months`, moderation item `queue`, decision `nextId`. `data` stays the list or object itself. `api/openapi.yaml` lists them per operation.

### `meta.mock`

- `true` when the response used a mocked third-party adapter (§3). Data from our own database is never mock.
- Also sent as header `X-Mock: true`.
- FE MSW responses always set `meta.mock: true`, so the FE dev badge shows which data is fake.
- Production refuses to start with any mock adapter, so `meta.mock` is always `false` there.

**Exceptions:** incoming webhooks reply in the provider's format; `/healthz`, `/readyz`, `/metrics` are plain.

---

## 2. Conventions

| Topic | Rule |
| --- | --- |
| Base | `/v1`; admin `/v1/admin/*`; JSON `camelCase` |
| Money | baht (THB) in JSON, up to 2 decimals; the database and services use integer satang and the DTO converts (`platform/money`) |
| Time | UTC RFC 3339 |
| IDs | UUIDv7; public codes readable (`PH-1008`, slugs) |
| Pagination | `?page=&pageSize=` (default 20, max 100; an endpoint may set its own default/max to match the FE constant, e.g. projects 9/50); cursor lists (chat, notifications) use `?cursor=&limit=`. Bad values → 422 `validation_failed` |
| Idempotency | `Idempotency-Key` header on create order, pay, refund, publish, viewing request |
| Uploads | presigned URL → client uploads to MinIO → confirm endpoint |
| Docs | Swagger UI `/docs`, spec `/v1/openapi.yaml`; Bruno collection `bruno/` |
| Auth | session cookie; CSRF token header on writes |

---

## 3. Third-party integrations

All **mocked** for now (`internal/integrations/<provider>/mock`). This table is the quick view of what we connect to outside.

| Integration | Adapter | Used by endpoints / jobs | Mock behaviour | Live later | Status |
| --- | --- | --- | --- | --- | --- |
| Google Sign-In | `oauth` (google) | `POST /auth/oauth/google`, `POST /me/linked/google` | fake consent page `GET /dev/oauth/:provider`; no `code` = fixed test user | Google OAuth, `localhost` callback | mock |
| LINE Login | `oauth` (line) | `POST /auth/oauth/line`, `POST /me/linked/line` | fake consent page `GET /dev/oauth/:provider`; no `code` = fixed test user | LINE Login, `localhost` callback | mock |
| Payment gateway | `payment` | `POST /me/cards`, `DELETE /me/cards/:id`, `POST /me/orders/:id/pay`, `POST /me/orders/:id/refund`, `POST /webhooks/payments`, job `payment.reconcile` | fake charges; signed webhooks; scenario rules below | Opn Payments (Omise) | mock |
| SMS (OTP) | `sms` | `POST /me/phone/otp` | code at `GET /dev/outbox`; `000000` always valid once a code was requested | Thai SMS provider | mock |
| LINE Messaging | `linemsg` | job `notification.send` | log + `/v1/dev/outbox` | LINE Official Account | mock |
| Geocoding / places | `geocoding` | `GET /geo/search`, `GET /geo/reverse` | lookup in seeded projects/districts | Longdo Map / Google Maps | mock |
| ID OCR + face match | `kyc` | `POST /me/kyc/documents`, `POST /me/kyc/submit` | echoes entered name, score 0.94; name `REJECT` fails | eKYC provider | mock |
| Image text detection | `vision` | job `photo.scan` (after `POST /me/drafts/:id/photos`) | flags files named `*phone*` / `*watermark*` | cloud OCR | mock |
| Google Calendar | `calendar` | `POST/DELETE /me/integrations/google-calendar`, job on `viewing.confirmed` | stores events in a table | Google Calendar API | mock |
| CAPTCHA (optional) | `captcha` | `POST /auth/register`, `POST /properties/:slug/reports` | passes; token `fail` fails | Cloudflare Turnstile | mock |
| Email | SMTP | job `notification.send` | **not mocked**: real SMTP to Mailpit | SES / Resend | real (local) |
| Object storage | S3 | uploads, invoices, exports | **not mocked**: MinIO is real S3 | S3 / R2 | real (local) |

**Payment mock scenarios**

| Input | Result |
| --- | --- |
| card `…4242` | success |
| card `…0002` | declined |
| amount ending `13` satang | gateway timeout (tests retry + reconcile) |
| PromptPay | `pending`, then `paid` after 5 s or via `/v1/dev/payments/:id/complete` |

**Switch:** `INTEGRATION_<NAME>=mock|live` (default `mock`): `GOOGLE`, `LINE_LOGIN`, `PAYMENT`, `SMS`, `LINE_MESSAGING`, `GEOCODING`, `KYC`, `VISION`, `CALENDAR`, `CAPTCHA`. The API and worker log the table at startup (`msg=integrations`), refuse `mock` in production and refuse `live` until that adapter exists.

**Mock framework** (`internal/integrations`): a mock adapter calls `integrations.MarkMock(ctx)` on every call (→ `meta.mock`, `X-Mock`), reads canned provider responses with `integrations.LoadFixture[T](fixturesFS, "name")` (`mock/fixtures/*.json`, unknown fields fail) and, for SMS/LINE, records what it "sent" with `devoutbox.Store.Record` (Redis list, read at `GET /v1/dev/outbox`). `/v1/dev/`* routes need `DEV_ENDPOINTS_ENABLED=true` (refused in production); disabled, they answer 404.

---

## 4. Endpoints

`new` = not in the FE mocks yet. FE work to add them is tracked in proptech-web issues (linked in the Note column).

### 4.1 Auth

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ✅ | POST | `/auth/register` | public | mock* | *CAPTCHA optional (not wired yet); sets `ph_session`, returns `X-CSRF-Token` |
| ✅ | POST | `/auth/login` | public | — | 429 after failed logins per email |
| ✅ | POST | `/auth/logout` | user | — | |
| ✅ | POST | `/auth/oauth/:provider` | public | mock | google, line; optional `{ code }`, without it the mock's test user; 409 `account_exists` / `email_required` |
| ✅ | POST | `/auth/verify-email` | public | — | never signs in |
| ✅ | POST | `/auth/resend-verification` | user | — | 202 |
| ✅ | POST | `/auth/forgot-password` | public | — | email via Mailpit |
| ✅ | POST | `/auth/reset-password` | public | — | signs out every device |
| ✅ | GET | `/auth/me` | public | — | `data: null` when signed out |

### 4.2 User account

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ✅ | GET | `/me/profile` | user | — | |
| ✅ | PATCH | `/me/profile` | user | — | `avatarUrl` takes a JPG/PNG data URL ≤ 5 MB (`null` removes it) and returns a public URL; this route has its own body limit |
| ✅ | PATCH | `/me/onboarding` | user | — | `{}` = skipped |
| ✅ | POST | `/me/password` | user | — | other devices signed out; 400 wrong current password, 409 `password_not_set`, 429 |
| ✅ | POST | `/me/phone/otp` | user | mock | SMS, 202; 400 without a phone |
| ✅ | POST | `/me/phone/verify` | user | — | returns `ProfileDto` |
| ✅ | POST | `/me/sessions/revoke-others` | user | — | |
| ✅ | POST | `/me/linked/:provider` | user | mock | optional `{ code }`; returns `ProfileDto` |
| ✅ | DELETE | `/me/linked/:provider` | user | — | 409 `last_sign_in_method` when nothing else signs in |
| ✅ | POST | `/me/data-export` | user | — | 202 `{ jobId }`; link emailed, works 72 h |
| ✅ | DELETE | `/me` | user | — | closed at once; anonymised after 30 days |

### 4.3 Catalog (public)

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ✅ | GET | `/properties/:slug` | public | — | 410 `gone` when closed or expired; `data` still holds the listing with `closed` |
| ✅ | GET | `/properties/:slug/nearby` | public | — | ≤ 5 km, same mode first; `limit` 6, max 24 |
| ✅ | POST | `/properties/:slug/enquiries` | public | — | saved as a lead (`form`); rate limit per IP |
| ✅ | GET | `/projects` | public | — | `meta.counts` per status |
| ✅ | GET | `/projects/:slug` | public | — | |
| ✅ | GET | `/projects/:slug/nearby` | public | — | |
| ✅ | GET | `/agents/:slug` | public | — | |
| ✅ | GET | `/stations` | public | — | |
| ✅ | GET | `/stations/nearby` | public | — | walk = straight line × 1.25, ≤ 1.5 km, max 3 |
| ✅ | GET | `/places/projects` | public | — | |
| ✅ | GET | `/categories` | public | — | |
| ⬜ | GET | `/geo/search` | seller | mock | **new**, C2 address search · web #44 |
| ⬜ | GET | `/geo/reverse` | seller | mock | **new**, C2 pin → address · web #44 |

### 4.4 Search and saved searches

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/properties` | public | — | all filters |
| ⬜ | GET | `/me/saved-searches` | user | — | |
| ⬜ | POST | `/me/saved-searches` | user | — | |
| ⬜ | PATCH | `/me/saved-searches/:id` | user | — | |
| ⬜ | DELETE | `/me/saved-searches/:id` | user | — | |

### 4.5 Favorites and compare

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/favorites` | user | — | |
| ⬜ | PUT | `/me/favorites/:propertyId` | user | — | |
| ⬜ | PATCH | `/me/favorites/:propertyId` | user | — | |
| ⬜ | DELETE | `/me/favorites/:propertyId` | user | — | |
| ⬜ | GET | `/compare` | public | — | `?ids=` max 3 |

### 4.6 Seller: posting

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/drafts` | seller | — | |
| ⬜ | POST | `/me/drafts` | seller | — | |
| ⬜ | GET | `/me/drafts/:id` | seller | — | |
| ⬜ | PATCH | `/me/drafts/:id` | seller | — | |
| ⬜ | DELETE | `/me/drafts/:id` | seller | — | |
| ⬜ | POST | `/me/drafts/:id/photos` | seller | mock* | *vision scan runs async |
| ⬜ | POST | `/me/drafts/:id/publish` | seller | — | idempotent; KYC gate for agents |
| ⬜ | GET | `/me/drafts/:id/submission` | seller | — | |
| ⬜ | GET | `/me/listing-quota` | seller | — | |

### 4.7 Seller: listings and workspace

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/listings` | seller | — | status tabs + counts |
| ⬜ | POST | `/me/listings/bulk` | seller | — | renew, close |
| ⬜ | GET | `/me/listings/:id` | seller | — | **new**, edit listing · web #38 |
| ⬜ | PATCH | `/me/listings/:id` | seller | — | **new**, web #38 |
| ⬜ | POST | `/me/listings/:id/resubmit` | seller | — | **new**, rejected → pending_review · web #38 |
| ⬜ | POST | `/me/listings/:id/photos` | seller | mock* | photo in edit mode, same rules as drafts · web #38 |
| ⬜ | GET | `/me/seller` | seller | — | |
| ⬜ | GET | `/me/seller/overview` | seller | — | KPIs, to-do |
| ⬜ | GET | `/me/leads` | seller | — | |

### 4.8 Messaging

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/threads` | user | — | |
| ⬜ | POST | `/me/threads` | user | — | |
| ⬜ | GET | `/me/threads/:id` | user | — | cursor messages |
| ⬜ | POST | `/me/threads/:id/messages` | user | — | encrypted at rest; pushes WS event |
| ⬜ | POST | `/me/threads/:id/read` | user | — | |
| ⬜ | GET | `/me/unread-counts` | user | — | |

### 4.9 Viewings

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/threads/:id/slots` | user | — | from lister availability |
| ⬜ | POST | `/me/threads/:id/viewings` | user | — | **buyer only**; expires in 24 h |
| ⬜ | GET | `/me/viewings` | user | — | |
| ⬜ | PATCH | `/me/viewings/:id` | user | — | confirm / counter / decline / cancel |
| ⬜ | GET | `/me/availability` | seller | — | |
| ⬜ | PUT | `/me/availability` | seller | — | |
| ⬜ | POST | `/projects/:slug/viewings` | user | — | show-unit booking |
| ⬜ | POST | `/me/integrations/google-calendar` | seller | mock | **new**, C10 connect · web #44 |
| ⬜ | DELETE | `/me/integrations/google-calendar` | seller | — | **new**, disconnect · web #44 |

### 4.10 Billing and payments

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/billing` | seller | — | credits, plan, tax info |
| ⬜ | PATCH | `/me/billing` | seller | — | tax invoice details |
| ⬜ | POST | `/me/cards` | seller | mock | payment |
| ⬜ | DELETE | `/me/cards/:id` | seller | mock | payment |
| ⬜ | POST | `/me/cards/:id/primary` | seller | — | |
| ⬜ | GET | `/me/orders` | seller | — | |
| ⬜ | POST | `/me/orders` | seller | — | idempotent |
| ⬜ | GET | `/me/orders/:id` | seller | — | |
| ⬜ | POST | `/me/orders/:id/coupon` | seller | — | |
| ⬜ | POST | `/me/orders/:id/pay` | seller | mock | payment; idempotent |
| ⬜ | POST | `/me/orders/:id/refund` | seller | mock | payment; > ฿1,000 needs Finance |
| ⬜ | POST | `/webhooks/payments` | gateway signature | mock | **new**, provider format; BE only (FE polls `GET /me/orders/:id`) |

### 4.11 Promotions

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/boost-options` | seller | — | from price book |
| ⬜ | POST | `/me/listings/promote` | seller | — | starts after publish |
| ⬜ | GET | `/promotions` | public | — | homepage pins |
| ⬜ | GET | `/ads` | public | — | |

### 4.12 KYC

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/kyc` | seller | — | |
| ⬜ | PATCH | `/me/kyc` | seller | — | |
| ⬜ | POST | `/me/kyc/documents` | seller | mock | presigned upload + OCR |
| ⬜ | DELETE | `/me/kyc/documents/:slot` | seller | — | |
| ⬜ | POST | `/me/kyc/submit` | seller | mock | face match |
| ⬜ | POST | `/me/kyc/restart` | seller | — | |

### 4.13 Reports

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | POST | `/properties/:slug/reports` | user | mock* | *CAPTCHA optional; auto-hide at 3 |

### 4.14 Content

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/articles` | public | — | |
| ⬜ | GET | `/articles/:slug` | public | — | |

### 4.15 Notifications

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/me/notifications` | user | — | cursor |
| ⬜ | PATCH | `/me/notifications/:id` | user | — | |
| ⬜ | POST | `/me/notifications/read-all` | user | — | |

### 4.16 Admin (E boards)

> The FE admin pages are built (web #24–#26), so the FE admin mocks are the contract (BE-05). Rows marked **new** are BE-only for now; the FE adds mocks for them (web issue linked in DEVLOG).

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | POST | `/admin/auth/login` | public | — | E11, returns 2FA challenge |
| ⬜ | POST | `/admin/auth/2fa` | public | — | TOTP |
| ⬜ | GET | `/admin/auth/me` | admin:any | — |  |
| ⬜ | POST | `/admin/auth/logout` | admin:any | — |  |
| ⬜ | GET | `/admin/queue-counts` | admin:any | — |  |
| ⬜ | GET | `/admin/dashboard` | admin:any | — | E1 KPIs |
| ⬜ | GET | `/admin/roles` | admin:super_admin | — | E10 |
| ⬜ | PUT | `/admin/roles/:userId` | admin:super_admin | — | **new**, BE-only until the FE mocks it |
| ⬜ | GET | `/admin/audit-log` | admin:super_admin | — | read-only, `?date=` |
| ⬜ | POST | `/admin/invites` | admin:super_admin | — |  |
| ⬜ | GET | `/admin/moderation` | admin:moderator | — | E2 queue, tab `counts` in meta |
| ⬜ | POST | `/admin/moderation/approve` | admin:moderator | — | bulk |
| ⬜ | GET | `/admin/moderation/:id` | admin:moderator | — | E3, `meta.queue` |
| ⬜ | POST | `/admin/moderation/:id/approve` | admin:moderator | — | starts paid promotion; `meta.nextId` |
| ⬜ | POST | `/admin/moderation/:id/return` | admin:moderator | — | reasons + message; refunds boosts |
| ⬜ | GET | `/admin/reports` | admin:moderator | — | E4, tab `counts` in meta |
| ⬜ | GET | `/admin/reports/:id` | admin:moderator | — | **new**, BE-only until the FE mocks it |
| ⬜ | GET | `/admin/reports/:id/messages` | admin:moderator | — | **reported thread only**; decrypts chat; audit-logged; **new**, BE-only until the FE mocks it |
| ⬜ | POST | `/admin/reports/:id/actions` | admin:moderator | — | hide, warn, suspend, dismiss |
| ⬜ | GET | `/admin/kyc` | admin:kyc_reviewer | — | E5, tab `counts` in meta |
| ⬜ | GET | `/admin/kyc/:id` | admin:kyc_reviewer | — | **new**, BE-only until the FE mocks it |
| ⬜ | POST | `/admin/kyc/:id/view` | admin:kyc_reviewer | — | reason required; audit-logged |
| ⬜ | GET | `/admin/kyc/:id/documents/:slot` | admin:kyc_reviewer | — | signed URL ≤ 5 min; audit-logged; **new**, BE-only until the FE mocks it |
| ⬜ | POST | `/admin/kyc/:id/decision` | admin:kyc_reviewer | — | approve, reject, needs_info |
| ⬜ | GET | `/admin/users` | admin:moderator | — | E6, `meta.platformTotal` |
| ⬜ | GET | `/admin/users/:id` | admin:moderator | — |  |
| ⬜ | POST | `/admin/users/:id/actions` | admin:moderator | — | suspend, unsuspend, ban |
| ⬜ | POST | `/admin/users/:id/reveal-phone` | admin:moderator | — | reason required; audit-logged |
| ⬜ | GET | `/admin/revenue` | admin:finance | — | E7 KPIs, `meta.months` |
| ⬜ | GET | `/admin/payments` | admin:finance | — | `?all=true` for export |
| ⬜ | GET | `/admin/payments/export` | admin:finance | — | CSV; **new**, BE-only until the FE mocks it |
| ⬜ | GET | `/admin/refunds` | admin:finance | — | **new**, BE-only until the FE mocks it |
| ⬜ | POST | `/admin/refunds/:id` | admin:finance | mock | payment refund; id = payment id |
| ⬜ | GET | `/admin/promo-slots` | admin:revenue | — | E8 `?week=` |
| ⬜ | POST | `/admin/promo-slots/pins/:id/move` | admin:revenue | — |  |
| ⬜ | PUT | `/admin/promo-slots/settings` | admin:revenue | — | price, slots/day |
| ⬜ | GET | `/admin/cms` | admin:editor | — | E9 |
| ⬜ | POST | `/admin/cms` | admin:editor | — |  |
| ⬜ | GET | `/admin/cms/:id` | admin:editor | — |  |
| ⬜ | PUT | `/admin/cms/:id` | admin:editor | — |  |
| ⬜ | DELETE | `/admin/cms/:id` | admin:editor | — | **new**, BE-only until the FE mocks it |
| ⬜ | POST | `/admin/cms/:id/publish` | admin:editor | — | now or scheduled |

### 4.17 Realtime

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ⬜ | GET | `/ws` | user | — | events: `message.new`, `thread.read`, `viewing.updated`, `notification.new`, `unread.counts` |

### 4.18 System and dev-only

| Status | Method | Path | Auth | Mock | Note |
| --- | --- | --- | --- | --- | --- |
| ✅ | GET | `/healthz` | public | — | plain JSON `{status}` |
| ✅ | GET | `/readyz` | public | — | `postgres`, `redis`, `minio` (every bucket exists); plain JSON `{status, checks}`, 503 if any fails |
| ⬜ | GET | `/metrics` | internal | — | Prometheus |
| ✅ | GET | `/openapi.yaml` | local/staging | — | OpenAPI spec (`DOCS_ENABLED`) |
| ✅ | GET | `/docs` | local/staging | — | Swagger UI (`DOCS_ENABLED`, refused in production) |
| ✅ | GET | `/dev/oauth/:provider` | local/staging | mock | fake consent page: `?redirect_uri=&state=`, one-time codes |
| ⬜ | POST | `/dev/payments/:id/complete` | local only | mock | fire webhook |
| ⬜ | POST | `/dev/payments/:id/fail` | local only | mock | |
| ✅ | GET | `/dev/outbox` | local/staging | mock | sent SMS / LINE, newest first (`DEV_ENDPOINTS_ENABLED`) |

---

## 5. Totals

| Group | Endpoints | Done |
| --- | --- | --- |
| From FE mocks (site 99, admin 34) | 133 | 31 |
| New, not in FE mocks yet (admin 8, geo 2, calendar 2, webhook 1, realtime 1) | 14 | 0 |
| System / dev / docs | 9 | 6 |
| **Total** (= operations in `api/openapi.yaml`, checked by a test) | **156** | **37** |
