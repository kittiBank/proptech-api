-- identity module (BE-11): Google and LINE accounts linked to a customer account.

-- +goose Up
CREATE TABLE oauth_accounts (
  id               uuid        PRIMARY KEY,
  user_id          uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider         text        NOT NULL CHECK (provider IN ('google', 'line')),
  provider_user_id text        NOT NULL CHECK (length(provider_user_id) BETWEEN 1 AND 255), -- the provider's "sub"
  email            text,                                  -- at the provider, may differ from users.email; NULL when not shared
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  -- A provider account signs in to one user; a user links one account per provider.
  CONSTRAINT oauth_accounts_identity_unique UNIQUE (provider, provider_user_id),
  CONSTRAINT oauth_accounts_user_provider_unique UNIQUE (user_id, provider)
);
CREATE TRIGGER oauth_accounts_set_updated_at BEFORE UPDATE ON oauth_accounts FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE oauth_accounts IS 'Google/LINE accounts that sign in to a customer account';

-- +goose Down
DROP TABLE oauth_accounts;
