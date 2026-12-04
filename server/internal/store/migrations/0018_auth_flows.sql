-- +goose Up
-- Self-service password reset + admin-issued user invitations. Tokens are stored
-- hashed (sha256 hex); the plaintext lives only in the emailed link.
-- +goose StatementBegin
CREATE TABLE password_reset_tokens (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TIMESTAMPTZ NOT NULL,
  used_at    TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_pwreset_user ON password_reset_tokens(user_id);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE user_invites (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id  BIGINT REFERENCES tenants(id) ON DELETE CASCADE,
  email      CITEXT NOT NULL,
  name       TEXT,
  role       TEXT NOT NULL CHECK (role IN ('admin','operator','viewer')),
  token_hash TEXT NOT NULL UNIQUE,
  invited_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  expires_at TIMESTAMPTZ NOT NULL,
  accepted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_invites_tenant ON user_invites(tenant_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS user_invites, password_reset_tokens CASCADE;
-- +goose StatementEnd
