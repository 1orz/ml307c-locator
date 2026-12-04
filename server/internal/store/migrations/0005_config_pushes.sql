-- +goose Up
-- Log of each config push so we can show whether the device confirmed it.
-- Confirmed when the device's config/reported echoes applied_ts >= this push's ts.
-- +goose StatementBegin
CREATE TABLE config_pushes (
  id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  device_id    BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  ts           BIGINT NOT NULL,
  payload      JSONB NOT NULL,
  status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','confirmed')),
  pushed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  confirmed_at TIMESTAMPTZ
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_config_pushes_device ON config_pushes(device_id, ts DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS config_pushes;
-- +goose StatementEnd
