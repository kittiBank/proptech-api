-- Baseline: extensions and helpers every module uses. Tables come with their modules (BE-10 onward).

-- +goose Up
-- PostGIS: listing/project points and radius search. pg_trgm: fuzzy keyword search.
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- set_updated_at keeps updated_at right for writes that skip GORM (raw SQL, bulk updates).
-- Attach it to each table that has updated_at:
--   CREATE TRIGGER listings_set_updated_at BEFORE UPDATE ON listings
--     FOR EACH ROW EXECUTE FUNCTION set_updated_at();
-- A value the app set is kept (services may use their own clock); it is only bumped when an
-- UPDATE left it unchanged.
-- +goose StatementBegin
CREATE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.updated_at IS NOT DISTINCT FROM OLD.updated_at THEN
    NEW.updated_at := now();
  END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- Extensions stay: they may predate this migration (the PostGIS image installs postgis and
-- postgis_topology on init) and other objects can depend on them.
DROP FUNCTION IF EXISTS set_updated_at();
