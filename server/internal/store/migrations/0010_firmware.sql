-- +goose Up
-- Firmware release registry: the platform owner uploads packages to the CDN and
-- registers each version here (version, download URL, checksum, note, who/when).
-- Model-global (not tenant scoped); superadmin manages it, all tenants upgrade to it.
-- +goose StatementBegin
CREATE TABLE firmware_releases (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid       UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  version    TEXT NOT NULL UNIQUE,
  url        TEXT NOT NULL,
  md5        TEXT,
  note       TEXT,
  created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS firmware_releases CASCADE;
-- +goose StatementEnd
