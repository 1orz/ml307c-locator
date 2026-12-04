-- +goose Up
-- +goose StatementBegin
CREATE TABLE lbs_lookups (
  id         BIGSERIAL PRIMARY KEY,
  device_id  BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  src        TEXT NOT NULL,            -- cell | wifi
  ok         BOOLEAN NOT NULL,
  lat        DOUBLE PRECISION,
  lon        DOUBLE PRECISION,
  radius     INT,
  scan_at    TIMESTAMPTZ,              -- when the underlying scan was captured
  err        TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_lbs_lookups_device ON lbs_lookups (device_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS lbs_lookups;
-- +goose StatementEnd
