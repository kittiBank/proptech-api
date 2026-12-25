-- identity + notification modules (BE-12): PDPA data exports, anonymised accounts, notification switches.

-- +goose Up
ALTER TABLE users ADD COLUMN anonymised_at timestamptz; -- personal data removed after the grace period
-- The daily sweep looks for closed accounts that still hold personal data.
CREATE INDEX users_to_anonymise ON users (deleted_at) WHERE deleted_at IS NOT NULL AND anonymised_at IS NULL;

CREATE TABLE data_exports (
  id         uuid        PRIMARY KEY,
  user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  status     text        NOT NULL CHECK (status IN ('pending', 'ready', 'failed', 'expired')),
  object_key text,                                       -- zip in the data-exports bucket; NULL until ready and once expired
  expires_at timestamptz,                                -- the emailed link stops working
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX data_exports_user ON data_exports (user_id, created_at);
CREATE TRIGGER data_exports_set_updated_at BEFORE UPDATE ON data_exports FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE data_exports IS 'PDPA copies of a user''s data: requested, built by the worker, emailed as a link';

-- Only switches that differ from the defaults (env NOTIFICATION_DEFAULT_*).
CREATE TABLE notification_preferences (
  id         uuid        PRIMARY KEY,
  user_id    uuid        NOT NULL,                       -- identity.users, no FK across modules
  topic      text        NOT NULL CHECK (topic IN ('saved_search', 'price_drop', 'message', 'listing_closed', 'new_project')),
  channel    text        NOT NULL CHECK (channel IN ('email', 'line', 'web')),
  enabled    boolean     NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT notification_preferences_switch_unique UNIQUE (user_id, topic, channel)
);
CREATE TRIGGER notification_preferences_set_updated_at BEFORE UPDATE ON notification_preferences FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE notification_preferences IS 'Notification switches a user changed from the default';

-- +goose Down
DROP TABLE notification_preferences;
DROP TABLE data_exports;
DROP INDEX users_to_anonymise;
ALTER TABLE users DROP COLUMN anonymised_at;
