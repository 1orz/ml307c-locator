-- +goose Up
-- Temporary high-frequency tracking: a device's loc interval is bumped to a fast
-- value, to be auto-reverted to prev_loc at revert_at by the API reverter loop.
-- +goose StatementBegin
CREATE TABLE track_mode (
  device_id  BIGINT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  prev_loc   INT,
  revert_at  TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS track_mode CASCADE;
-- +goose StatementEnd
