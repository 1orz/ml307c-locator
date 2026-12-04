-- +goose Up
-- Per-device master switch for server-side AGNSS reference-location (seed) injection.
-- When false, ingest stops pushing {"cmd":"seed",...} to the device on LBS lookups, so
-- a possibly-wrong LBS prior can no longer poison the GNSS solution — used to isolate
-- "won't fix despite good signal" issues. Default true = keep existing behavior.
-- +goose StatementBegin
ALTER TABLE devices ADD COLUMN IF NOT EXISTS seed_enabled BOOLEAN NOT NULL DEFAULT true;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE devices DROP COLUMN IF EXISTS seed_enabled;
-- +goose StatementEnd
