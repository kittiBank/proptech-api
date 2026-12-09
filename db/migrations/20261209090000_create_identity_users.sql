-- identity module (BE-10): customer accounts, one-time email tokens and PDPA consent records.
-- Admin accounts are separate (admin_users, BE-28); OAuth links come in BE-11.

-- +goose Up
CREATE TABLE users (
  id                  uuid        PRIMARY KEY,
  email               text        NOT NULL CHECK (length(email) BETWEEN 3 AND 254),
  email_verified_at   timestamptz,
  password_hash       text,                              -- argon2id PHC string; NULL for Google/LINE-only accounts
  password_changed_at timestamptz,
  first_name          text        NOT NULL CHECK (length(first_name) BETWEEN 1 AND 80),
  last_name           text        NOT NULL CHECK (length(last_name) BETWEEN 1 AND 80),
  phone               text,                              -- Thai mobile 0812345678
  phone_verified_at   timestamptz,
  line_id             text,
  language            text        NOT NULL DEFAULT 'th' CHECK (language IN ('th', 'en')),
  avatar_key          text,                              -- MinIO object key
  account_type        text        CHECK (account_type IN ('seeker', 'owner', 'agent', 'developer')), -- NULL until onboarding
  onboarded_at        timestamptz,
  preferences         jsonb,                             -- FE UserPreferences
  marketing_opt_in    boolean     NOT NULL DEFAULT false,
  status              text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'banned')),
  joined_via          text        NOT NULL CHECK (joined_via IN ('email', 'google', 'line')),
  last_login_at       timestamptz,
  deleted_at          timestamptz,                       -- soft delete: 30-day grace, then anonymised
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now()
);
-- One live account per email, case-insensitive; a deleted account frees its email.
CREATE UNIQUE INDEX users_email_unique ON users (lower(email)) WHERE deleted_at IS NULL;
-- Shared-phone fraud check (phone is not unique).
CREATE INDEX users_phone ON users (phone) WHERE phone IS NOT NULL;
CREATE TRIGGER users_set_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE users IS 'Customer accounts (buyers, owners, agents); admins live in admin_users';
COMMENT ON COLUMN users.password_hash IS 'argon2id PHC string; NULL when the account only signs in with Google/LINE';

-- Single-use tokens sent by email. Only the SHA-256 is stored; the raw token is only in the email.
CREATE TABLE auth_tokens (
  id         uuid        PRIMARY KEY,
  user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  purpose    text        NOT NULL CHECK (purpose IN ('verify_email', 'reset_password')),
  token_hash text        NOT NULL UNIQUE,                -- hex SHA-256 of the raw token
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,                                -- single use
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
-- A new token voids the user's older unused ones of the same purpose.
CREATE INDEX auth_tokens_open ON auth_tokens (user_id, purpose) WHERE used_at IS NULL;
CREATE TRIGGER auth_tokens_set_updated_at BEFORE UPDATE ON auth_tokens FOR EACH ROW EXECUTE FUNCTION set_updated_at();

COMMENT ON TABLE auth_tokens IS 'Email verification and password reset tokens (hash only, single use)';

-- Append-only PDPA record: every consent given or withdrawn, with the document version.
CREATE TABLE user_consents (
  id         uuid        PRIMARY KEY,
  user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       text        NOT NULL CHECK (kind IN ('terms', 'privacy', 'marketing')),
  version    text        NOT NULL CHECK (length(version) BETWEEN 1 AND 40),
  granted    boolean     NOT NULL,                       -- withdraw = a new row with false
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_consents_user ON user_consents (user_id, kind, created_at);

COMMENT ON TABLE user_consents IS 'Append-only consent history (PDPA): terms, privacy, marketing';

-- +goose Down
DROP TABLE user_consents;
DROP TABLE auth_tokens;
DROP TABLE users;
