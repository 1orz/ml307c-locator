-- +goose Up
-- Serial-log master switch on the device config channel (desired + reported),
-- mirroring firmware loc_cfg.log_en:
--   log : 1=serial debug logging enabled, 0=silent
-- Nullable so "set only some fields" keeps working like loc/status/pm/etc.
-- +goose StatementBegin
ALTER TABLE device_config_desired  ADD COLUMN log INT;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_config_reported ADD COLUMN log INT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE device_config_desired  DROP COLUMN IF EXISTS log;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_config_reported DROP COLUMN IF EXISTS log;
-- +goose StatementEnd
