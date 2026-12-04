-- +goose Up
-- Unregistered SNs seen on the broker, awaiting manual confirmation.
-- +goose StatementBegin
CREATE TABLE discovered_devices (
  sn         TEXT PRIMARY KEY,
  first_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
  msg_count  BIGINT NOT NULL DEFAULT 1,
  last_topic TEXT,
  last_lat   DOUBLE PRECISION,
  last_lon   DOUBLE PRECISION,
  status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','ignored'))
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_discovered_pending ON discovered_devices(last_seen DESC) WHERE status = 'pending';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS discovered_devices;
-- +goose StatementEnd
