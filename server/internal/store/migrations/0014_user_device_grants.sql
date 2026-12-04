-- +goose Up
-- Per-device authorization: when a user has ANY grant rows, they are restricted to
-- exactly those devices; a user with NO rows sees the whole tenant (backward compatible).
-- +goose StatementBegin
CREATE TABLE user_device_grants (
  user_id   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_id BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, device_id)
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_udg_user ON user_device_grants(user_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS user_device_grants CASCADE;
-- +goose StatementEnd
