# Data model (v1)

Every table and field the API needs, designed from the FE contract (`proptech-web/src/types/api.ts`, `property.ts`) and `PROJECT_OVERVIEW.md`. All tables and decisions reviewed and agreed 2026-12-04 (decisions at the end). Tables are migrated by their module issues. Each module issue turns its section into goose migrations; `db/schema.sql` then shows what really exists. If a module issue changes its design, update this file in the same PR.

**Status:** ⬜ planned · ✅ migrated (update when the migration is merged)

## Conventions (all tables)

| Rule | Detail |
| --- | --- |
| Primary key | `id uuid` (UUIDv7 from Go, `ids.New()`); seeded rows use `ids.Seed(kind, feId)` |
| Timestamps | `created_at`, `updated_at timestamptz NOT NULL` + `set_updated_at` trigger. Append-only tables (marked **append-only**) have no `updated_at` |
| Soft delete | `deleted_at timestamptz` only where retention needs it (marked) |
| Money | `bigint` **satang** (฿1 = 100). The FE sends and receives THB; DTO mapping converts |
| Enums | `text` + `CHECK (col IN (…))`, same strings as the FE types |
| Text | `text` + length `CHECK` where the FE has a limit (e.g. note ≤ 200) |
| Geo | `geography(Point, 4326)` for map points; distances via PostGIS (`ST_DWithin`, `ST_Distance`) |
| Lists of simple values | `text[]` (features, stations codes, tags); objects that are only read whole → `jsonb` |
| Foreign keys | **Only inside a module.** A column pointing to another module's table is a plain `uuid` with an index (marked `→ module.table`); the owning module's service/events keep it consistent. Keeps modules separable (`ARCHITECTURE.md`) |
| Sensitive | chat text, ID numbers, TOTP secrets, card tokens are encrypted (AES-256-GCM: `*_ciphertext`, `*_nonce`, `key_id`) or masked |
| Counts shown on pages | computed by query or kept in a stats table; never trusted from the client |

Not in Postgres (by design): sessions, phone OTP codes, rate limits, unread-count cache → **Redis**; files (photos, KYC, invoices, exports) → **MinIO**, the DB keeps the object key.

## Overview

```mermaid
flowchart LR
  identity[identity<br/>users · oauth · tokens · consents · admins]
  catalog[catalog<br/>listings · photos · projects · stations · places]
  search[search<br/>listing_search · saved_searches]
  engagement[engagement<br/>favorites]
  posting[posting<br/>drafts · draft_photos]
  messaging[messaging<br/>threads · messages]
  viewing[viewing<br/>viewing_requests · availability · leads]
  billing[billing<br/>plans · orders · payments · credit · invoices]
  promotion[promotion<br/>listing_promotions · homepage_pins]
  trust[trust<br/>kyc · reports · moderation · audit_log]
  content[content<br/>articles · ads · help · legal]
  notification[notification<br/>notifications · preferences]

  catalog -->|poster_id| identity
  posting -->|publish → listing| catalog
  search -->|read model from listing.* events| catalog
  engagement --> catalog
  messaging --> catalog
  viewing --> messaging
  billing --> identity
  promotion --> catalog
  promotion --> billing
  trust --> catalog
  trust --> identity
  notification --> identity
```

| Module | Tables | Issue |
| --- | --- | --- |
| identity | `users`, `oauth_accounts`, `auth_tokens`, `user_consents`, `user_status_events`, `data_exports`, `agent_profiles`, `admin_users`, `admin_roles`, `admin_invites` | BE-10, 11, 12, 28 |
| catalog | `listings`, `listing_photos`, `listing_stations`, `listing_daily_stats`, `projects`, `project_photos`, `project_unit_types`, `project_milestones`, `developers`, `transit_lines`, `stations`, `places`, `categories` | BE-13, 17, 18 |
| search | `listing_search`, `saved_searches` | BE-14 |
| engagement | `favorites` | BE-15 |
| posting | `listing_drafts`, `draft_photos` | BE-17 |
| messaging | `threads`, `thread_participants`, `messages` | BE-19 |
| viewing | `viewing_requests`, `availabilities`, `leads`, `project_viewings` | BE-21, 18 |
| billing | `plans`, `price_book`, `subscriptions`, `billing_accounts`, `credit_ledger`, `saved_cards`, `orders`, `order_items`, `payments`, `coupons`, `coupon_redemptions`, `invoices`, `invoice_sequences`, `refunds` | BE-22, 23 |
| promotion | `listing_promotions`, `homepage_pins`, `promo_settings` | BE-24 |
| trust | `kyc_applications`, `kyc_documents`, `reports`, `report_cases`, `moderation_items`, `audit_log` | BE-25, 26, 29 |
| content | `articles`, `article_revisions`, `ads`, `help_faqs`, `legal_documents` | BE-16, 30 |
| notification | `notifications`, `notification_preferences`, `notification_deliveries` | BE-27 |
| platform | `outbox`, `processed_messages` (+ goose's `goose_db_version`) | BE-08 |

**68 tables.** Columns `id`, `created_at`, `updated_at` are left out of the tables below unless something is special about them.

---

## identity

```mermaid
erDiagram
  users ||--o{ oauth_accounts : links
  users ||--o{ auth_tokens : has
  users ||--o{ user_consents : gives
  users ||--o{ user_status_events : has
  users ||--o{ data_exports : requests
  users ||--o| agent_profiles : "is agent"
  admin_roles ||--o{ admin_users : grants
  admin_roles ||--o{ admin_invites : for
  users {
    uuid id PK
    text email UK
    text password_hash
    text account_type
    text status
  }
  agent_profiles {
    uuid user_id FK
    text slug UK
  }
  admin_users {
    uuid id PK
    text email UK
    text role_id FK
  }
```

### `users` ✅
| Column | Type | Notes |
| --- | --- | --- |
| email | text NOT NULL | unique on `lower(email)` |
| email_verified_at | timestamptz | `emailVerified` = not null |
| password_hash | text | argon2id; NULL for Google/LINE-only accounts |
| password_changed_at | timestamptz | |
| first_name, last_name | text NOT NULL | |
| phone | text | Thai mobile `0812345678`; index (shared-phone fraud check) |
| phone_verified_at | timestamptz | cleared when `phone` changes |
| line_id | text | |
| language | text NOT NULL | `th` \| `en`, default `th` |
| avatar_key | text | MinIO object key, `avatars/<random>` in the public `listing-photos` bucket |
| account_type | text | `seeker` \| `owner` \| `agent` \| `developer`; NULL until onboarding (FE `UserRole` + poster kind `developer`) |
| onboarded_at | timestamptz | `onboarded` = not null |
| preferences | jsonb | FE `UserPreferences` (intent, types, lines, budget, alerts) |
| marketing_opt_in | boolean NOT NULL | |
| status | text NOT NULL | `active` \| `suspended` \| `banned`; `pending_kyc` is derived from KYC, not stored |
| joined_via | text NOT NULL | `email` \| `google` \| `line` |
| last_login_at | timestamptz | |
| deleted_at | timestamptz | **soft delete:** 30-day grace, then anonymised (PDPA) |
| anonymised_at | timestamptz | personal data removed; the row stays for orders and invoices |

### `oauth_accounts` ✅
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL FK → users | unique with `provider` (one account per provider) |
| provider | text NOT NULL | `google` \| `line` |
| provider_user_id | text NOT NULL | unique with `provider` |
| email | text | at the provider, may differ from `users.email`; shown as `linked.google`; NULL when not shared |

### `auth_tokens` ✅
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid FK → users | |
| purpose | text NOT NULL | `verify_email` \| `reset_password` |
| token_hash | text NOT NULL UNIQUE | SHA-256; the raw token is only in the email |
| expires_at | timestamptz NOT NULL | |
| used_at | timestamptz | single use |

### `user_consents` ✅ (append-only, PDPA record)
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid FK → users | |
| kind | text NOT NULL | `terms` \| `privacy` \| `marketing` |
| version | text NOT NULL | legal document version accepted |
| granted | boolean NOT NULL | withdraw = new row with `false` |

### `user_status_events` ⬜ (append-only)
Suspend / unsuspend / ban history (`AdminUserDetailDto.suspension`).
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid FK → users | |
| status | text NOT NULL | new status |
| reason | text | |
| actor_admin_id | uuid FK → admin_users | |

### `data_exports` ✅
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid FK → users | |
| status | text NOT NULL | `pending` \| `ready` \| `failed` \| `expired` |
| object_key | text | zip in `data-exports` bucket |
| expires_at | timestamptz | link validity |

### `agent_profiles` ✅
Public agent page (`AgentProfileDto`). Counts and areas are computed from listings.
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid FK → users, UNIQUE | |
| slug | text NOT NULL UNIQUE | `/agents/:slug` |
| company | text | |
| team_size | int | |
| about | text NOT NULL | |
| years_experience | int NOT NULL | |
| languages | text[] NOT NULL | |
| working_hours | text NOT NULL | display text |
| response_minutes | int NOT NULL | refreshed by a job from chat replies |

### `admin_users` ⬜
Separate from `users`: own login, 2FA, session cookie.
| Column | Type | Notes |
| --- | --- | --- |
| email | text NOT NULL | unique on `lower(email)` |
| name, title | text NOT NULL | |
| role_id | text FK → admin_roles | |
| password_hash | text NOT NULL | argon2id |
| totp_ciphertext, totp_nonce, key_id | bytea, bytea, text | encrypted TOTP secret |
| status | text NOT NULL | `active` \| `disabled` |
| last_login_at | timestamptz | |

### `admin_roles` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| id | **text PK** | `super_admin`, `moderator`, `kyc_reviewer`, `finance`, `revenue`, `editor` (fixed ids, exception to uuid) |
| name, description | text NOT NULL | |
| sections | text[] NOT NULL | `AdminSection` values |

### `admin_invites` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| email | text NOT NULL | |
| role_id | text FK → admin_roles | |
| token_hash | text NOT NULL UNIQUE | |
| invited_by | uuid FK → admin_users | |
| expires_at, accepted_at | timestamptz | |

---

## catalog

```mermaid
erDiagram
  listings ||--o{ listing_photos : has
  listings ||--o{ listing_stations : near
  listings ||--o{ listing_daily_stats : counts
  stations ||--o{ listing_stations : ""
  transit_lines ||--o{ stations : has
  developers ||--o{ projects : builds
  projects ||--o{ listings : contains
  projects ||--o{ project_photos : has
  projects ||--o{ project_unit_types : offers
  projects ||--o{ project_milestones : tracks
  listings {
    uuid id PK
    text code UK
    text slug UK
    text status
    uuid poster_id "→ identity.users"
    uuid project_id FK
    geography point
  }
  projects {
    uuid id PK
    text slug UK
    uuid developer_id FK
    geography point
  }
  stations {
    uuid id PK
    text code UK
    text line_id FK
  }
```

### `listings` ✅
`PropertyDetail` + seller fields (`SellerListingDto`).
| Column | Type | Notes |
| --- | --- | --- |
| code | text NOT NULL UNIQUE | `PH-1008`, from a sequence |
| slug | text NOT NULL UNIQUE | |
| poster_id | uuid NOT NULL | → identity.users; index |
| poster_kind | text NOT NULL | `owner` \| `agent` \| `developer` |
| status | text NOT NULL | `pending_review` \| `published` \| `rejected` \| `expired` \| `closed` (drafts live in posting) |
| hidden | boolean NOT NULL | auto-hide at `REPORT_AUTO_HIDE` reports (env, default 3) / admin hide; not public while true |
| deal | text NOT NULL | `sale` \| `rent` \| `both` (decision 1) |
| sale_price, rent_price | bigint | satang; the one(s) the deal needs (`CHECK`) |
| price_negotiable | boolean NOT NULL | |
| transfer_fee | text | `split` \| `buyer` \| `seller` |
| common_fee | bigint | satang / month |
| deposit_months, advance_months, min_contract_months | int | rentals |
| type | text NOT NULL | `condo` \| `house` \| `townhouse` \| `land` \| `commercial` |
| title | text NOT NULL | |
| description | text NOT NULL | |
| highlight | text | card line |
| highlights, features, facilities | text[] NOT NULL | amenity ids |
| area | numeric(10,2) NOT NULL | always m² (usable area; land listings: land size converted to m²), so filters and price/m² compare |
| land_size | numeric(10,2) | always ตร.ว. (houses, land) |
| bedrooms, bathrooms | int NOT NULL | |
| floor, total_floors, parking | int | |
| furnishing | text | `fully` \| `partly` \| `unfurnished` |
| facing | text | |
| year_built | int | Buddhist era, as entered; the API sends the Gregorian year |
| pet_friendly | boolean NOT NULL | |
| project_id | uuid FK → projects | |
| project_name | text | when not a known project |
| house_no, soi, road, subdistrict, district, province | text | address parts; `district` indexed |
| location_id | text | area id (station area page) |
| address | text NOT NULL | display address |
| point | geography(Point,4326) NOT NULL | GiST index |
| exact_location | boolean NOT NULL | false = show an approximate pin |
| video_url | text | |
| is_verified | boolean NOT NULL | listing checked by the team |
| view_count | bigint NOT NULL | total; daily in `listing_daily_stats` |
| submitted_at, published_at, expires_at | timestamptz | `expires_at` = published + `LISTING_TTL_DAYS` (env, default 60) |
| reject_reason | text | last review message |
| closed_reason | text | `sold` \| `rented` \| `removed` |
| closed_at | timestamptz | |
| source_draft_id | uuid | → posting.listing_drafts |

Pinned / featured / bumped state lives in `promotion`; the search read model copies it.

### `listing_photos` ✅
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid FK → listings | |
| position | int NOT NULL | 0 = cover; unique with `listing_id` |
| object_key | text NOT NULL | original; resized variants by naming convention. Sample data holds a full URL, sent as it is |
| alt | text NOT NULL | |
| is_floor_plan | boolean NOT NULL | |
| width, height | int | after `photo.process` |
| phash | bigint | perceptual hash (duplicate check) |

### `listing_stations` ✅
Stations shown on the listing (max 3); the closest one is the card's `station`.
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid FK → listings | unique with `station_id` |
| station_id | uuid FK → stations | |
| distance_m | int NOT NULL | walking distance |

### `listing_daily_stats` ⬜
Migrated with the seller overview (BE-18), which also starts counting views.
Seller overview (`views7d`, `dailyViews`, `leads`). One row per listing per Bangkok day.
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid FK → listings | unique with `day` |
| day | date NOT NULL | |
| views | int NOT NULL | |
| leads_call, leads_chat, leads_line | int NOT NULL | |

### `developers` ✅
| Column | Type | Notes |
| --- | --- | --- |
| name | text NOT NULL UNIQUE | |
| slug | text NOT NULL UNIQUE | |
| sales_phone | text | default for its projects |

### `projects` ✅
`ProjectDetail`.
| Column | Type | Notes |
| --- | --- | --- |
| slug | text NOT NULL UNIQUE | |
| name | text NOT NULL | trigram index (`/places/projects?q=`) |
| developer_id | uuid FK → developers | |
| type | text NOT NULL | `condo` \| `house` \| `townhouse` |
| status | text NOT NULL | `pre-sale` \| `under-construction` \| `ready` |
| progress | int | 0–100 |
| progress_updated_at | timestamptz | |
| completion_year | int NOT NULL | |
| launched_at | date NOT NULL | |
| starting_price | bigint NOT NULL | satang |
| reservation_fee | bigint | satang |
| units, units_left, buildings, floors | int NOT NULL | |
| land_size | numeric(10,2) | ตร.ว. |
| parking_ratio | int | 0–100 |
| size_min, size_max | numeric(10,2) NOT NULL | |
| size_unit | text NOT NULL | `sqm` \| `sqwah` |
| summary, description | text NOT NULL | |
| facilities | text[] NOT NULL | |
| promotion_title, promotion_detail | text | developer's promo text |
| sales_phone | text NOT NULL | |
| district, subdistrict, province, road, address | text | |
| point | geography(Point,4326) NOT NULL | |
| cover_key, cover_alt | text NOT NULL | |
| is_featured | boolean NOT NULL | projects page hero |

### `project_photos` ✅
| Column | Type | Notes |
| --- | --- | --- |
| project_id | uuid FK → projects | |
| position | int NOT NULL | |
| object_key, alt | text NOT NULL | |

### `project_unit_types` ✅
| Column | Type | Notes |
| --- | --- | --- |
| project_id | uuid FK → projects | |
| name | text NOT NULL | |
| bedrooms | int NOT NULL | |
| area | numeric(10,2) NOT NULL | |
| price | bigint NOT NULL | satang, starting |
| units_left | int NOT NULL | |
| position | int NOT NULL | |

### `project_milestones` ✅
| Column | Type | Notes |
| --- | --- | --- |
| project_id | uuid FK → projects | |
| title, detail | text NOT NULL | |
| date_label | text NOT NULL | display text ("ไตรมาส 2 2570") |
| state | text NOT NULL | `done` \| `current` \| `upcoming` |
| position | int NOT NULL | |

### `transit_lines` ✅
| Column | Type | Notes |
| --- | --- | --- |
| id | **text PK** | `bts-sukhumvit`, `bts-silom`, `mrt-blue` (fixed ids) |
| name, short_name | text NOT NULL | |
| position | int NOT NULL | |

### `stations` ✅
A station and its area page (`LocationArea`).
| Column | Type | Notes |
| --- | --- | --- |
| code | text NOT NULL UNIQUE | `E6` |
| line_id | text FK → transit_lines | |
| area_id | text NOT NULL UNIQUE | `thonglor` (FE `LocationArea.id`) |
| name, name_en | text NOT NULL | |
| description | text NOT NULL | |
| image_key, image_alt | text NOT NULL | |
| point | geography(Point,4326) NOT NULL | |
| median_price_per_sqm | bigint | satang; refreshed by a job |
| position | int NOT NULL | order on the line |

`listingCount` is computed (or cached in Redis), not stored.

### `places` ✅
Points of interest for "nearby places" on listing and project pages.
| Column | Type | Notes |
| --- | --- | --- |
| name | text NOT NULL | |
| category | text NOT NULL | `shopping` \| `hospital` \| `education` \| `park` \| `office` |
| point | geography(Point,4326) NOT NULL | GiST index |

### `categories` ✅
| Column | Type | Notes |
| --- | --- | --- |
| type | text NOT NULL UNIQUE | property type |
| label, description | text NOT NULL | |
| position | int NOT NULL | |

---

## search

### `listing_search` ⬜
Read model for `GET /properties`, kept in sync from `listing.*` and `promotion.*` events. One row per **public** listing (published, not hidden).
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid PK | → catalog.listings (no own `id`) |
| slug, code, title | text NOT NULL | |
| modes | text[] NOT NULL | `{buy}`, `{rent}` or both |
| type | text NOT NULL | |
| sale_price, rent_price | bigint | satang |
| bedrooms | int NOT NULL | |
| area | numeric(10,2) NOT NULL | |
| station_codes | text[] NOT NULL | GIN index |
| station_distance_m | int | closest |
| point | geography(Point,4326) NOT NULL | map bounds |
| project_id, poster_id | uuid | `?project=`, `?agent=` |
| poster_kind | text NOT NULL | |
| district | text | |
| search_text | text NOT NULL | title + project + district + station; trigram GIN |
| tsv | tsvector | full text |
| is_pinned | boolean NOT NULL | |
| pinned_position | int | booked order |
| featured_until, bumped_at | timestamptz | ranking |
| card | jsonb NOT NULL | the `PropertyDto` card, so list pages need no joins |
| posted_at | timestamptz NOT NULL | sort |

### `saved_searches` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | → identity.users |
| name | text NOT NULL | |
| query | text NOT NULL | normalised query string; unique with `user_id` (same query → existing) |
| alert_email, alert_line | boolean NOT NULL | |
| frequency | text NOT NULL | `instant` \| `daily` \| `weekly` |
| last_opened_at | timestamptz | `newCount` = listings since then |
| last_notified_at | timestamptz | digest job |

Max per user from env `MAX_SAVED_SEARCHES` (default 10), checked in the service.

---

## engagement

### `favorites` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | → identity.users; unique with `listing_id` |
| listing_id | uuid NOT NULL | → catalog.listings |
| saved_price | bigint NOT NULL | satang at save time (price-drop badge) |
| note | text NOT NULL | `CHECK (length(note) <= 200)` |
| listing_snapshot | jsonb NOT NULL | card at save time, shown when the listing is closed |

`savedAt` = `created_at`. Compare is stateless (`GET /compare?ids=`): no table. Recently viewed: not in the FE yet, no table.

---

## posting

### `listing_drafts` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | → identity.users |
| listing_id | uuid | → catalog.listings once published (edit flow) |
| values | jsonb NOT NULL | FE `DraftValues` minus photos; validated per step in the service |
| completed_steps | text[] NOT NULL | `PostStep` values |
| status | text NOT NULL | `open` \| `published` \| `discarded` |
| published_at | timestamptz | |

### `draft_photos` ⬜
Copied into `catalog.listing_photos` on publish (same object key).
| Column | Type | Notes |
| --- | --- | --- |
| draft_id | uuid FK → listing_drafts | |
| position | int NOT NULL | 0 = cover |
| object_key | text NOT NULL | |
| name | text NOT NULL | original file name |
| mime_type | text NOT NULL | |
| size_bytes | bigint NOT NULL | |
| width, height | int NOT NULL | |
| status | text NOT NULL | `processing` \| `ready` \| `rejected` |
| reason | text | why rejected |
| is_floor_plan | boolean NOT NULL | |

Cleanup: a job marks `open` drafts not updated for `DRAFT_TTL_DAYS` (env, default 90) as `discarded` and deletes their photos in MinIO.

Listing quota (`GET /me/listing-quota`) = count of the user's live listings vs. the plan's `listing_limit`: no table.

---

## messaging

```mermaid
erDiagram
  threads ||--|{ thread_participants : has
  threads ||--o{ messages : contains
  threads {
    uuid id PK
    text subject_kind
    uuid subject_id
    uuid buyer_id
  }
  thread_participants {
    uuid thread_id FK
    uuid user_id
    text role
    timestamptz last_read_at
  }
  messages {
    uuid id PK
    uuid thread_id FK
    uuid sender_id
    bytea body_ciphertext
  }
```

### `threads` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| subject_kind | text NOT NULL | `property` \| `project` \| `agent` \| `support` |
| subject_id | uuid | listing / project / agent user; NULL for support |
| buyer_id | uuid NOT NULL | → identity.users; the person who started the thread |
| last_message_at | timestamptz NOT NULL | inbox order |
| last_message_preview_ciphertext, …_nonce, key_id | bytea, bytea, text | encrypted, for the inbox row |

One thread per buyer and subject: unique index on `(subject_kind, subject_id, buyer_id)` (`NULLS NOT DISTINCT`, so also one support thread per user). Two fast clicks return the same thread. `thread_participants` still holds roles and read state.

### `thread_participants` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| thread_id | uuid FK → threads | unique with `user_id` |
| user_id | uuid NOT NULL | → identity.users |
| role | text NOT NULL | `buyer` \| `lister` \| `support` |
| last_read_at | timestamptz | unread = messages after this from others; my message's `readAt` = the other side's value |

### `messages` ⬜ (append-only)
| Column | Type | Notes |
| --- | --- | --- |
| thread_id | uuid FK → threads | index `(thread_id, created_at)` |
| sender_id | uuid NOT NULL | → identity.users |
| kind | text NOT NULL | `text` \| `viewing` \| `system` |
| body_ciphertext, body_nonce | bytea NOT NULL | AES-256-GCM; never plain text |
| key_id | text NOT NULL | key rotation |
| viewing_id | uuid | → viewing.viewing_requests, for `viewing` cards |

Retention: deleted `MESSAGE_RETENTION_DAYS` (env, default 365) after the thread's last message (job), unless a report is open.

---

## viewing

### `viewing_requests` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| thread_id | uuid NOT NULL | → messaging.threads |
| listing_id | uuid NOT NULL | → catalog.listings |
| buyer_id, lister_id | uuid NOT NULL | → identity.users; indexes |
| slot | timestamptz NOT NULL | requested start |
| backup_slot, proposed_slot, confirmed_slot | timestamptz | |
| party_size | int NOT NULL | |
| note | text | |
| status | text NOT NULL | `requested` \| `confirmed` \| `counter_proposed` \| `declined` \| `expired` \| `cancelled` \| `completed` |
| expires_at | timestamptz NOT NULL | created + `VIEWING_REQUEST_TTL_HOURS` (env, default 24) |
| responded_at | timestamptz | |

One open request per thread: partial unique index on `thread_id` where status in (`requested`, `counter_proposed`).

### `availabilities` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL UNIQUE | → identity.users |
| weekday_start, weekday_end | time | NULL = closed |
| weekend_start, weekend_end | time | NULL = closed |
| gap_minutes | int NOT NULL | |

### `leads` ✅ (append-only)
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid NOT NULL | → catalog.listings |
| lister_id | uuid NOT NULL | → identity.users; index `(lister_id, created_at)` |
| buyer_id | uuid | → identity.users; NULL for guests |
| name | text NOT NULL | |
| phone | text | |
| phone_verified | boolean NOT NULL | |
| channel | text NOT NULL | `call` \| `chat` \| `line` \| `form` (decision 4) |
| message | text | enquiry form text |
| thread_id | uuid | → messaging.threads, chat leads |

### `project_viewings` ⬜
`POST /projects/:slug/viewings`.
| Column | Type | Notes |
| --- | --- | --- |
| project_id | uuid NOT NULL | → catalog.projects |
| unit_type_id | uuid | → catalog.project_unit_types |
| user_id | uuid | → identity.users when signed in |
| name, phone | text NOT NULL | |
| visit_date | date NOT NULL | |
| status | text NOT NULL | `new` \| `sent` (to the developer) |

---

## billing

```mermaid
erDiagram
  plans ||--o{ subscriptions : "subscribed as"
  billing_accounts ||--o{ credit_ledger : moves
  orders ||--|{ order_items : contains
  orders ||--o{ payments : "paid by"
  orders ||--o| invoices : bills
  orders }o--o| coupons : uses
  coupons ||--o{ coupon_redemptions : ""
  payments ||--o{ refunds : ""
  saved_cards ||--o{ payments : charges
  orders {
    uuid id PK
    uuid user_id
    text kind
    bigint amount
    text status
  }
  payments {
    uuid id PK
    text provider_charge_id UK
  }
```

### `plans` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| id | **text PK** | `free` \| `agent_pro` \| `agency` |
| name | text NOT NULL | "นายหน้า Pro" |
| price_monthly, price_yearly | bigint NOT NULL | satang, VAT included |
| listing_limit | int NOT NULL | free owners: 2 |
| bump_quota, featured_quota | int NOT NULL | per period |
| active | boolean NOT NULL | |

### `price_book` ⬜
Prices admins change (CODE_RULES §9). One row per sellable item.
| Column | Type | Notes |
| --- | --- | --- |
| code | text NOT NULL UNIQUE | `boost.bump`, `boost.auto_bump`, `boost.featured`, `boost.homepage_pin` |
| title, description | text NOT NULL | |
| price | bigint NOT NULL | satang, VAT included |
| days | int | |
| badge | text | |
| active | boolean NOT NULL | |

### `subscriptions` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | → identity.users; one current per user |
| plan_id | text FK → plans | |
| cycle | text NOT NULL | `monthly` \| `yearly` |
| status | text NOT NULL | `active` \| `cancelled` \| `expired` |
| current_period_start, current_period_end | timestamptz NOT NULL | `renewsAt` |
| auto_renew | boolean NOT NULL | |

### `billing_accounts` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL UNIQUE | → identity.users |
| credit_balance | bigint NOT NULL | satang; `CHECK (>= 0)`; changed only with a ledger row in the same tx; paying with too little credit → `402 insufficient_credit` |
| auto_top_up | boolean NOT NULL | |
| tax_type | text NOT NULL | `personal` \| `company` |
| tax_name, tax_id, tax_branch, tax_address, tax_email | text | invoice details |

### `credit_ledger` ⬜ (append-only)
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | |
| delta | bigint NOT NULL | satang, + top-up / refund, − spend |
| balance_after | bigint NOT NULL | |
| reason | text NOT NULL | `top_up` \| `spend` \| `refund` \| `adjust` |
| order_id | uuid FK → orders | |

### `saved_cards` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | |
| provider_token | text NOT NULL | gateway token, never the card number |
| brand | text NOT NULL | `visa` \| `mastercard` \| `jcb` |
| last4 | text NOT NULL | |
| exp_month, exp_year | int NOT NULL | |
| is_primary | boolean NOT NULL | one per user (partial unique index) |
| deleted_at | timestamptz | **soft delete** (old payments point at it) |

### `orders` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | |
| kind | text NOT NULL | `plan` \| `credit` \| `promotion` |
| title, detail | text | |
| list_price, discount, amount, subtotal, vat | bigint NOT NULL | satang; `amount = list_price − discount`, `subtotal + vat = amount`; VAT from env `VAT_RATE_BPS` (default 700 = 7%), stored per order so a rate change never alters old orders |
| coupon_id | uuid FK → coupons | |
| status | text NOT NULL | `pending` \| `paid` \| `failed` \| `refund_requested` \| `refunded` |
| method | text | `promptpay` \| `card` \| `credit` |
| plan_id, cycle | text | plan orders |
| failure_reason | text | |
| paid_at | timestamptz | |
| idempotency_key | text | unique with `user_id` |

### `order_items` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| order_id | uuid FK → orders | |
| price_code | text NOT NULL | `price_book.code` or `plan.agent_pro.yearly` / `credit` |
| listing_id | uuid | → catalog.listings, promotion items |
| amount | bigint NOT NULL | satang |

### `payments` ⬜
One row per attempt.
| Column | Type | Notes |
| --- | --- | --- |
| order_id | uuid FK → orders | |
| provider | text NOT NULL | `mock` now |
| provider_charge_id | text UNIQUE | webhook idempotency |
| method | text NOT NULL | |
| card_id | uuid FK → saved_cards | |
| amount | bigint NOT NULL | |
| status | text NOT NULL | `pending` \| `succeeded` \| `failed` |
| qr_payload | text | PromptPay |
| qr_expires_at | timestamptz | |
| failure_reason | text | |
| raw | jsonb | provider response (no card data) |

### `coupons` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| code | text NOT NULL UNIQUE | upper-case |
| kind | text NOT NULL | `percent` \| `fixed` |
| value | bigint NOT NULL | percent × 100 or satang |
| applies_to | text[] | order kinds; NULL = all |
| max_uses, max_uses_per_user | int | |
| valid_from, valid_to | timestamptz | |
| active | boolean NOT NULL | |

### `coupon_redemptions` ⬜ (append-only)
| Column | Type | Notes |
| --- | --- | --- |
| coupon_id | uuid FK → coupons | |
| user_id | uuid NOT NULL | |
| order_id | uuid FK → orders UNIQUE | |

### `invoices` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| order_id | uuid FK → orders UNIQUE | |
| number | text NOT NULL UNIQUE | `INV-2569-000123` |
| issued_at | timestamptz NOT NULL | |
| tax_snapshot | jsonb NOT NULL | buyer tax details at issue time |
| subtotal, vat, amount | bigint NOT NULL | |
| object_key | text | PDF in `invoices` bucket |

Kept `INVOICE_RETENTION_YEARS` (env, default 5), then archived.

### `invoice_sequences` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| year_be | int PK | Buddhist year (no uuid) |
| last_no | int NOT NULL | `UPDATE … RETURNING` in the invoice tx: no gaps |

### `refunds` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| payment_id | uuid FK → payments | |
| amount | bigint NOT NULL | |
| reason | text NOT NULL | |
| status | text NOT NULL | `requested` \| `approved` \| `rejected` \| `refunded` |
| needs_finance | boolean NOT NULL | amount over env `REFUND_FINANCE_THRESHOLD` (satang), decided when the refund is created |
| decided_by | uuid | → identity.admin_users |
| decided_at | timestamptz | |
| note | text | |

---

## promotion

### `listing_promotions` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid NOT NULL | → catalog.listings |
| user_id | uuid NOT NULL | buyer |
| kind | text NOT NULL | `bump` \| `auto_bump` \| `featured` \| `homepage_pin` |
| paid_with | text NOT NULL | `package` \| `credit` \| `order` (package quota usage = count of `package`) |
| order_id | uuid | → billing.orders |
| status | text NOT NULL | `waiting_review` \| `active` \| `ended` \| `cancelled` \| `refunded` |
| starts_at, ends_at | timestamptz | start after the listing is published |
| last_bumped_at, next_bump_at | timestamptz | auto-bump job |

### `homepage_pins` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid NOT NULL | |
| promotion_id | uuid FK → listing_promotions | NULL for partner pins |
| buyer_name | text NOT NULL | display |
| district | text NOT NULL | district cap |
| start_day, end_day | date NOT NULL | Bangkok days, inclusive |
| source | text NOT NULL | `purchase` \| `partner` |

Capacity per day and district cap are checked in the service under a lock (`SELECT … FOR UPDATE` on `promo_settings`).

### `promo_settings` ⬜
Single row, kept in the DB (not env) because admins change it from the admin screen; it is also the row the booking lock takes.
| Column | Type | Notes |
| --- | --- | --- |
| price_week | bigint NOT NULL | satang |
| slots_per_day | int NOT NULL | 24 |
| partner_reserved | int NOT NULL | |
| district_cap | int NOT NULL | |

---

## trust

### `kyc_applications` ⬜
One row per attempt.
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | → identity.users |
| attempt | int NOT NULL | unique with `user_id` |
| status | text NOT NULL | `in_progress` \| `submitted` \| `needs_info` \| `approved` \| `rejected` |
| first_name, last_name | text | |
| id_number_ciphertext, id_number_nonce, key_id | bytea, bytea, text | 13-digit ID, encrypted |
| id_number_masked | text | `x-xxxx-xxxxx-12-3`, kept after deletion |
| birth_date | date | |
| phone | text | |
| company_name, company_registration_no | text | |
| company_skipped | boolean NOT NULL | |
| completed_steps, fix_steps | text[] NOT NULL | `KycStep` values |
| ocr_name | text | mock OCR |
| id_expires_year | int | |
| face_match | numeric(4,3) | 0–1 |
| checks | jsonb | `KycCheckDto[]` |
| submitted_at, decided_at | timestamptz | |
| decided_by | uuid | → identity.admin_users |
| review_note | text | |

### `kyc_documents` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| application_id | uuid FK → kyc_applications | unique with `slot` |
| slot | text NOT NULL | `id_front` \| `id_back` \| `selfie` \| `company` |
| object_key | text NOT NULL | private bucket |
| name, mime_type | text NOT NULL | |
| size_bytes | bigint NOT NULL | ≤ 10 MB |
| deleted_at | timestamptz | **soft delete:** file removed `KYC_FILE_RETENTION_DAYS` (env, default 90) after the decision |

### `reports` ⬜ (append-only)
One per person per report.
| Column | Type | Notes |
| --- | --- | --- |
| case_id | uuid FK → report_cases | |
| listing_id | uuid NOT NULL | → catalog.listings |
| reporter_id | uuid | → identity.users; NULL for guests |
| reporter_verified | boolean NOT NULL | phone verified (`reporters.verified`) |
| reason | text NOT NULL | `scam` \| `inaccurate` \| `unavailable` \| `duplicate` \| `other` |
| details | text | ≤ 1000; required for `other` |

### `report_cases` ⬜
Reports on one listing grouped into a case for admins.
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid NOT NULL | one open case per listing (partial unique index) |
| reported_user_id | uuid NOT NULL | |
| reason | text NOT NULL | main reason |
| severity | text NOT NULL | `high` \| `medium` \| `low` |
| status | text NOT NULL | `open` \| `awaiting_reporter` \| `resolved` \| `dismissed` |
| report_count | int NOT NULL | auto-hide at `REPORT_AUTO_HIDE` (env, default 3) |
| system_flag | boolean NOT NULL | |
| assignee_id | uuid | → identity.admin_users |
| opened_at | timestamptz NOT NULL | |
| resolution_action | text | `suspend` \| `hide_listing` \| `warn` \| `dismiss` \| `request_info` |
| resolved_by | uuid | |
| resolved_at | timestamptz | |
| resolution_note | text | |

### `moderation_items` ⬜
One per submission of a listing.
| Column | Type | Notes |
| --- | --- | --- |
| listing_id | uuid NOT NULL | → catalog.listings |
| status | text NOT NULL | `pending` \| `returned` \| `spot_check` \| `done` |
| auto_outcome | text | `approve` \| `reject` \| `human` |
| flags | jsonb NOT NULL | `ModerationFlagDto[]` |
| checks | jsonb NOT NULL | checklist |
| market_band | text | `below` \| `market` \| `above` |
| paid | boolean NOT NULL | `paid_first` sort |
| submitted_at | timestamptz NOT NULL | SLA |
| outcome | text | `approved` \| `returned` |
| reasons | text[] | `ModerationReturnReason` |
| message | text | to the lister |
| decided_by | uuid | → identity.admin_users |
| decided_at | timestamptz | |

### `audit_log` ⬜ (append-only)
| Column | Type | Notes |
| --- | --- | --- |
| actor_admin_id | uuid | → identity.admin_users; NULL = system |
| actor_role | text | role at the time |
| action | text NOT NULL | `kyc.documents_viewed`, `user.suspended`, `report.messages_read` … |
| target_type | text NOT NULL | `user` \| `listing` \| `kyc` \| `report` \| `payment` \| … |
| target_id | uuid | index `(target_type, target_id)` |
| note | text | reason / ticket |
| metadata | jsonb | |
| request_id | text | link to logs |

Kept `AUDIT_LOG_RETENTION_DAYS` (env, default 730). A trigger rejects `UPDATE` and `DELETE`; only the retention job may delete, by setting `SET LOCAL app.audit_retention = 'on'` in its transaction.

---

## content

### `articles` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| slug | text NOT NULL UNIQUE | |
| title, excerpt | text NOT NULL | trigram on title |
| category | text NOT NULL | `buying` \| `renting` \| `selling` \| `finance` \| `location` \| `new-projects` |
| tags | text[] NOT NULL | |
| cover_key, cover_alt | text NOT NULL | |
| cover_caption | text | |
| author | text NOT NULL | |
| reviewed_by | text | "ตรวจทานโดยทนายความ" |
| reviewer_admin_id | uuid | → identity.admin_users (CMS review) |
| seo_description | text NOT NULL | ≤ 160 |
| body | jsonb NOT NULL | `ArticleBlock[]` |
| related | jsonb | `ArticleRelatedListings` |
| reading_minutes | int NOT NULL | computed on save |
| featured | boolean NOT NULL | |
| status | text NOT NULL | `draft` \| `in_review` \| `scheduled` \| `published` |
| scheduled_at, published_at | timestamptz | |
| updated_by | uuid | → identity.admin_users |
| deleted_at | timestamptz | **soft delete** (CMS delete) |

### `article_revisions` ⬜ (append-only)
All revisions are kept (no trimming).
| Column | Type | Notes |
| --- | --- | --- |
| article_id | uuid FK → articles | |
| snapshot | jsonb NOT NULL | saved fields |
| note | text | |
| by_admin_id | uuid | |

### `ads` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| placement | text NOT NULL | `home-feed` |
| sponsor, title, description, cta_label, href | text NOT NULL | |
| image_key, image_alt | text NOT NULL | |
| position | int NOT NULL | |
| active_from, active_to | timestamptz | |

### `help_faqs` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| topic | text NOT NULL | |
| question, answer | text NOT NULL | trigram on question (help search) |
| position | int NOT NULL | |

### `legal_documents` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| kind | text NOT NULL | `terms` \| `privacy` \| `cookies` |
| version | text NOT NULL | unique with `kind`; consents point at it |
| body | jsonb NOT NULL | sections |
| effective_at | timestamptz NOT NULL | |

---

## notification

### `notifications` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | index `(user_id, created_at)` |
| kind | text NOT NULL | `price_drop` \| `viewing` \| `new_match` \| `listing_closed` \| `new_project` |
| title, detail, href | text NOT NULL | |
| read_at | timestamptz | `read` = not null |
| source_message_id | uuid | the event that made it; unique with `user_id` (idempotent consumer) |

Retention: a job deletes notifications older than `NOTIFICATION_RETENTION_DAYS` (env, default 90).

### `notification_preferences` ✅
Only rows that differ from the defaults. Defaults per topic × channel are in the notification module config (env-overridable), so changing a default needs no backfill.
| Column | Type | Notes |
| --- | --- | --- |
| user_id | uuid NOT NULL | unique with `topic`, `channel` |
| topic | text NOT NULL | `saved_search` \| `price_drop` \| `message` \| `listing_closed` \| `new_project` |
| channel | text NOT NULL | `email` \| `line` \| `web` |
| enabled | boolean NOT NULL | |

### `notification_deliveries` ⬜
| Column | Type | Notes |
| --- | --- | --- |
| notification_id | uuid FK → notifications | |
| channel | text NOT NULL | `email` \| `line` \| `web` |
| status | text NOT NULL | `pending` \| `sent` \| `failed` \| `skipped` |
| attempts | int NOT NULL | |
| sent_at | timestamptz | |
| last_error | text | short reason, no PII |

---

## platform

### `outbox` ✅ (BE-08)
Written by services in their transaction (`outbox.Writer`), published by the worker relay. No `updated_at`: only `published_at` / `attempts` / `last_error` change.
| Column | Type | Notes |
| --- | --- | --- |
| id | uuid PK | = message id (AMQP `message_id`) |
| exchange | text NOT NULL | `proptech.events` \| `proptech.jobs` \| `proptech.delayed` |
| routing_key | text NOT NULL | message type |
| payload | jsonb NOT NULL | the JSON body (`id`, `type`, `occurredAt`, `data`) |
| headers | jsonb NOT NULL | `x-request-id` |
| delay_ms | bigint | `proptech.delayed` only (`CHECK`) |
| created_at | timestamptz NOT NULL | relay order |
| published_at | timestamptz | NULL = waiting; partial index on unsent rows |
| attempts, last_error | int, text | failed publishes |

Sent rows deleted after `OUTBOX_RETENTION_DAYS` (env, default 7); unsent rows never.

### `processed_messages` ✅ (BE-08, append-only)
| Column | Type | Notes |
| --- | --- | --- |
| consumer | text NOT NULL | queue name; PK with `message_id` (no uuid id) |
| message_id | uuid NOT NULL | |
| processed_at | timestamptz NOT NULL | written in the handler's transaction; cleaned after `PROCESSED_MESSAGES_RETENTION_DAYS` (env, default 30) |

---

## Decisions (confirmed 2026-12-04)

| # | Topic | Decision | Applies in |
| --- | --- | --- | --- |
| 1 | Sale + rent in one listing | One `listings` row with `deal` (`sale` \| `rent` \| `both`) and `sale_price` / `rent_price`. Search returns a `both` listing under buy and under rent, each time with the matching `mode` and `price`, so `PropertyDto` stays unchanged | BE-13, BE-14, BE-17 |
| 2 | Foreign keys across modules | **None.** A column pointing to another module's table is a plain `uuid` + index; the owning module's service or events keep it consistent. FKs only inside a module | all |
| 3 | Append-only tables | No `updated_at` (rows are never changed): `messages`, `leads`, `reports`, `credit_ledger`, `audit_log`, `user_consents`, `user_status_events`, `coupon_redemptions`, `article_revisions`, `processed_messages`. Exception written in CODE_RULES §3 | all |
| 4 | Enquiry form | Saved as a `leads` row with channel `form` (plus `message`). The FE adds `form` to `LeadChannel` (web issue to open) | BE-13, BE-18 |
| 5 | Agencies | No agency tables until the FE has agency screens; the `agency` plan exists in `plans` | later |
| 6 | Search | `listing_search` read model owned by the search module, fed by `listing.*` and `promotion.*` events (as `ARCHITECTURE.md`) | BE-14 |
| 7 | Admin accounts | Separate `admin_users` table (own login, 2FA, session); never mixed with customer `users` | BE-28 |
| 8 | Rule values (limits, timers, retention) | From env with a default, read by the owning module's config (CLAUDE.md: nothing hard-coded). Moved to a DB settings table only when the FE has an admin screen for them (as `promo_settings` already is). Each module issue adds its own vars to `.env.example` | all |
| 9 | Units | `listings.area` is always m²; `land_size` is always ตร.ว. | BE-13, BE-17 |
| 10 | Duplicate threads | `threads.buyer_id` + unique `(subject_kind, subject_id, buyer_id)` `NULLS NOT DISTINCT` | BE-19 |
| 11 | Audit log | Trigger blocks `UPDATE` / `DELETE`; only the retention job may delete | BE-29 |
| 12 | Kept as drafted | phone not unique (indexed); one `account_type` per user; 6 fixed admin roles; address as text; drafts as jsonb; weekday + weekend availability; `402 insufficient_credit`; all article revisions kept | — |
