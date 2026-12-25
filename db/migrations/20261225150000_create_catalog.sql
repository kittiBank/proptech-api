-- catalog module (BE-13): transit, places, categories, developers, projects, listings.
-- identity: public agent profiles. viewing: leads (the enquiry form; DATA_MODEL decision 4).

-- +goose Up
CREATE TABLE transit_lines (
  id         text        PRIMARY KEY,                    -- fixed ids: bts-sukhumvit, bts-silom, mrt-blue
  name       text        NOT NULL,
  short_name text        NOT NULL,
  position   int         NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER transit_lines_set_updated_at BEFORE UPDATE ON transit_lines FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE stations (
  id                   uuid        PRIMARY KEY,
  code                 text        NOT NULL UNIQUE,      -- E6
  line_id              text        NOT NULL REFERENCES transit_lines (id),
  area_id              text        NOT NULL UNIQUE,      -- FE LocationArea.id: thonglor
  name                 text        NOT NULL,
  name_en              text        NOT NULL,
  description          text        NOT NULL,
  image_key            text        NOT NULL,
  image_alt            text        NOT NULL,
  point                geography(Point, 4326) NOT NULL,
  median_price_per_sqm bigint      CHECK (median_price_per_sqm >= 0), -- satang
  position             int         NOT NULL,             -- order on the line
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stations_line ON stations (line_id, position);
CREATE INDEX stations_point ON stations USING gist (point);
CREATE TRIGGER stations_set_updated_at BEFORE UPDATE ON stations FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE places (
  id         uuid        PRIMARY KEY,
  name       text        NOT NULL,
  category   text        NOT NULL CHECK (category IN ('shopping', 'hospital', 'education', 'park', 'office')),
  point      geography(Point, 4326) NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX places_point ON places USING gist (point);
CREATE TRIGGER places_set_updated_at BEFORE UPDATE ON places FOR EACH ROW EXECUTE FUNCTION set_updated_at();
COMMENT ON TABLE places IS 'Points of interest for "nearby places" on listing and project pages';

CREATE TABLE categories (
  id          uuid        PRIMARY KEY,
  type        text        NOT NULL UNIQUE CHECK (type IN ('condo', 'house', 'townhouse', 'land', 'commercial')),
  label       text        NOT NULL,
  description text        NOT NULL,
  position    int         NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER categories_set_updated_at BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE developers (
  id          uuid        PRIMARY KEY,
  name        text        NOT NULL UNIQUE,
  slug        text        NOT NULL UNIQUE,
  sales_phone text,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER developers_set_updated_at BEFORE UPDATE ON developers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE projects (
  id                  uuid          PRIMARY KEY,
  slug                text          NOT NULL UNIQUE,
  name                text          NOT NULL,
  developer_id        uuid          NOT NULL REFERENCES developers (id),
  type                text          NOT NULL CHECK (type IN ('condo', 'house', 'townhouse')),
  status              text          NOT NULL CHECK (status IN ('pre-sale', 'under-construction', 'ready')),
  progress            int           CHECK (progress BETWEEN 0 AND 100),
  progress_updated_at timestamptz,
  completion_year     int           NOT NULL,
  launched_at         date          NOT NULL,
  starting_price      bigint        NOT NULL CHECK (starting_price >= 0), -- satang
  reservation_fee     bigint        CHECK (reservation_fee >= 0),         -- satang
  units               int           NOT NULL,
  units_left          int           NOT NULL,
  buildings           int           NOT NULL,
  floors              int           NOT NULL,
  land_size           numeric(10,2),                     -- square wah
  parking_ratio       int           CHECK (parking_ratio >= 0), -- % of units; houses can have 200
  size_min            numeric(10,2) NOT NULL,
  size_max            numeric(10,2) NOT NULL,
  size_unit           text          NOT NULL CHECK (size_unit IN ('sqm', 'sqwah')),
  summary             text          NOT NULL,
  description         text          NOT NULL,
  facilities          text[]        NOT NULL DEFAULT '{}',
  promotion_title     text,
  promotion_detail    text,
  sales_phone         text          NOT NULL,
  district            text          NOT NULL,
  subdistrict         text,
  province            text          NOT NULL,
  road                text,
  address             text          NOT NULL,
  point               geography(Point, 4326) NOT NULL,
  cover_key           text          NOT NULL,
  cover_alt           text          NOT NULL,
  is_featured         boolean       NOT NULL DEFAULT false,
  created_at          timestamptz   NOT NULL DEFAULT now(),
  updated_at          timestamptz   NOT NULL DEFAULT now()
);
CREATE INDEX projects_developer ON projects (developer_id);
CREATE INDEX projects_launched ON projects (launched_at DESC);
CREATE INDEX projects_name_trgm ON projects USING gin (name gin_trgm_ops);
CREATE INDEX projects_point ON projects USING gist (point);
CREATE TRIGGER projects_set_updated_at BEFORE UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE project_photos (
  id         uuid        PRIMARY KEY,
  project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  position   int         NOT NULL,
  object_key text        NOT NULL,
  alt        text        NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT project_photos_position_unique UNIQUE (project_id, position)
);
CREATE TRIGGER project_photos_set_updated_at BEFORE UPDATE ON project_photos FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE project_unit_types (
  id         uuid          PRIMARY KEY,
  project_id uuid          NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name       text          NOT NULL,
  bedrooms   int           NOT NULL,
  area       numeric(10,2) NOT NULL,
  price      bigint        NOT NULL CHECK (price >= 0),  -- satang
  units_left int           NOT NULL,
  position   int           NOT NULL,
  created_at timestamptz   NOT NULL DEFAULT now(),
  updated_at timestamptz   NOT NULL DEFAULT now(),
  CONSTRAINT project_unit_types_position_unique UNIQUE (project_id, position)
);
CREATE TRIGGER project_unit_types_set_updated_at BEFORE UPDATE ON project_unit_types FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE project_milestones (
  id         uuid        PRIMARY KEY,
  project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  title      text        NOT NULL,
  detail     text        NOT NULL,
  date_label text        NOT NULL,                       -- display text
  state      text        NOT NULL CHECK (state IN ('done', 'current', 'upcoming')),
  position   int         NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT project_milestones_position_unique UNIQUE (project_id, position)
);
CREATE TRIGGER project_milestones_set_updated_at BEFORE UPDATE ON project_milestones FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE listings (
  id                  uuid          PRIMARY KEY,
  code                text          NOT NULL UNIQUE,     -- PH-1008
  slug                text          NOT NULL UNIQUE,
  poster_id           uuid          NOT NULL,            -- identity.users, no FK across modules
  poster_kind         text          NOT NULL CHECK (poster_kind IN ('owner', 'agent', 'developer')),
  status              text          NOT NULL CHECK (status IN ('pending_review', 'published', 'rejected', 'expired', 'closed')),
  hidden              boolean       NOT NULL DEFAULT false, -- reports or an admin: not public
  deal                text          NOT NULL CHECK (deal IN ('sale', 'rent', 'both')),
  sale_price          bigint        CHECK (sale_price > 0),  -- satang
  rent_price          bigint        CHECK (rent_price > 0),  -- satang per month
  price_negotiable    boolean       NOT NULL DEFAULT false,
  transfer_fee        text          CHECK (transfer_fee IN ('split', 'buyer', 'seller')),
  common_fee          bigint        CHECK (common_fee >= 0), -- satang per month
  deposit_months      int,
  advance_months      int,
  min_contract_months int,
  type                text          NOT NULL CHECK (type IN ('condo', 'house', 'townhouse', 'land', 'commercial')),
  title               text          NOT NULL,
  description         text          NOT NULL,
  highlight           text,
  highlights          text[]        NOT NULL DEFAULT '{}',
  features            text[]        NOT NULL DEFAULT '{}',
  facilities          text[]        NOT NULL DEFAULT '{}',
  area                numeric(10,2) NOT NULL,            -- square metres
  land_size           numeric(10,2),                     -- square wah
  bedrooms            int           NOT NULL,
  bathrooms           int           NOT NULL,
  floor               int,
  total_floors        int,
  parking             int,
  furnishing          text          CHECK (furnishing IN ('fully', 'partly', 'unfurnished')),
  facing              text,
  year_built          int,                               -- Buddhist era, as entered
  pet_friendly        boolean       NOT NULL DEFAULT false,
  project_id          uuid          REFERENCES projects (id),
  project_name        text,                              -- when it is not a known project
  house_no            text,
  soi                 text,
  road                text,
  subdistrict         text,
  district            text          NOT NULL,
  province            text          NOT NULL,
  location_id         text,                              -- stations.area_id
  address             text          NOT NULL,
  point               geography(Point, 4326) NOT NULL,
  exact_location      boolean       NOT NULL DEFAULT true,
  video_url           text,
  is_verified         boolean       NOT NULL DEFAULT false,
  view_count          bigint        NOT NULL DEFAULT 0,
  submitted_at        timestamptz,
  published_at        timestamptz,
  expires_at          timestamptz,                       -- NULL: never (sample data)
  reject_reason       text,
  closed_reason       text          CHECK (closed_reason IN ('sold', 'rented', 'removed')),
  closed_at           timestamptz,
  source_draft_id     uuid,                              -- posting.listing_drafts
  created_at          timestamptz   NOT NULL DEFAULT now(),
  updated_at          timestamptz   NOT NULL DEFAULT now(),
  CONSTRAINT listings_price_for_deal CHECK (
    (deal = 'rent' OR sale_price IS NOT NULL) AND (deal = 'sale' OR rent_price IS NOT NULL)),
  CONSTRAINT listings_published_at CHECK (status <> 'published' OR published_at IS NOT NULL),
  CONSTRAINT listings_closed CHECK (status <> 'closed' OR (closed_reason IS NOT NULL AND closed_at IS NOT NULL))
);
CREATE INDEX listings_poster ON listings (poster_id);
CREATE INDEX listings_project ON listings (project_id) WHERE project_id IS NOT NULL;
CREATE INDEX listings_district ON listings (district);
-- Nearby and count queries only look at public listings.
CREATE INDEX listings_public_point ON listings USING gist (point) WHERE status = 'published' AND NOT hidden;
CREATE INDEX listings_public_type ON listings (type) WHERE status = 'published' AND NOT hidden;
CREATE TRIGGER listings_set_updated_at BEFORE UPDATE ON listings FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE listing_photos (
  id            uuid        PRIMARY KEY,
  listing_id    uuid        NOT NULL REFERENCES listings (id) ON DELETE CASCADE,
  position      int         NOT NULL,                    -- 0 = cover
  object_key    text        NOT NULL,                    -- in the listing-photos bucket; a full URL only in sample data
  alt           text        NOT NULL,
  is_floor_plan boolean     NOT NULL DEFAULT false,
  width         int,
  height        int,
  phash         bigint,                                  -- perceptual hash (duplicate check)
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT listing_photos_position_unique UNIQUE (listing_id, position)
);
CREATE TRIGGER listing_photos_set_updated_at BEFORE UPDATE ON listing_photos FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE listing_stations (
  id         uuid        PRIMARY KEY,
  listing_id uuid        NOT NULL REFERENCES listings (id) ON DELETE CASCADE,
  station_id uuid        NOT NULL REFERENCES stations (id),
  distance_m int         NOT NULL CHECK (distance_m >= 0), -- walking distance
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT listing_stations_unique UNIQUE (listing_id, station_id)
);
CREATE INDEX listing_stations_station ON listing_stations (station_id);
CREATE TRIGGER listing_stations_set_updated_at BEFORE UPDATE ON listing_stations FOR EACH ROW EXECUTE FUNCTION set_updated_at();
COMMENT ON TABLE listing_stations IS 'Stations shown on a listing (max 3); the closest one is on its card';

CREATE TABLE agent_profiles (
  id               uuid        PRIMARY KEY,
  user_id          uuid        NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
  slug             text        NOT NULL UNIQUE,
  company          text,
  team_size        int         CHECK (team_size > 0),
  about            text        NOT NULL,
  years_experience int         NOT NULL CHECK (years_experience >= 0),
  languages        text[]      NOT NULL DEFAULT '{}',
  working_hours    text        NOT NULL,                 -- display text
  response_minutes int         NOT NULL CHECK (response_minutes > 0),
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER agent_profiles_set_updated_at BEFORE UPDATE ON agent_profiles FOR EACH ROW EXECUTE FUNCTION set_updated_at();
COMMENT ON TABLE agent_profiles IS 'Public agent page (/agents/:slug)';

-- Append-only: rows change only when a closed account is anonymised.
CREATE TABLE leads (
  id             uuid        PRIMARY KEY,
  listing_id     uuid        NOT NULL,                   -- catalog.listings
  lister_id      uuid        NOT NULL,                   -- identity.users
  buyer_id       uuid,                                   -- identity.users; NULL for guests
  name           text        NOT NULL,
  phone          text,
  phone_verified boolean     NOT NULL DEFAULT false,
  channel        text        NOT NULL CHECK (channel IN ('call', 'chat', 'line', 'form')),
  message        text,                                   -- enquiry form text
  thread_id      uuid,                                   -- messaging.threads, chat leads
  created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX leads_lister ON leads (lister_id, created_at);
CREATE INDEX leads_buyer ON leads (buyer_id) WHERE buyer_id IS NOT NULL;
COMMENT ON TABLE leads IS 'People who contacted a lister (enquiry form, call, chat, LINE)';

-- +goose Down
DROP TABLE leads;
DROP TABLE agent_profiles;
DROP TABLE listing_stations;
DROP TABLE listing_photos;
DROP TABLE listings;
DROP TABLE project_milestones;
DROP TABLE project_unit_types;
DROP TABLE project_photos;
DROP TABLE projects;
DROP TABLE developers;
DROP TABLE categories;
DROP TABLE places;
DROP TABLE stations;
DROP TABLE transit_lines;
