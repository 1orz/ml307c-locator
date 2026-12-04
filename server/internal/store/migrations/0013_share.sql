-- +goose Up
-- Time-limited, revocable read-only share links for a device's live location
-- (family/guest sharing). The token is the URL secret; access needs no login.
-- +goose StatementBegin
CREATE TABLE share_links (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  token      TEXT NOT NULL UNIQUE,
  device_id  BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  tenant_id  BIGINT NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL,
  revoked    BOOLEAN NOT NULL DEFAULT false,
  created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_share_device ON share_links(device_id) WHERE NOT revoked;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS share_links CASCADE;
-- +goose StatementEnd
