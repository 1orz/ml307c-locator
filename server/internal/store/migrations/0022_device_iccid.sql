-- +goose Up
-- SIM card identity: ICCID auto-captured from telemetry so the UI can show which
-- card sits in which device. Kept in sync on change (SIM swaps must be reflected).
-- +goose StatementBegin
ALTER TABLE devices
  ADD COLUMN iccid TEXT;  -- SIM ICCID (19-20 digits), reported by firmware telemetry
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE devices DROP COLUMN IF EXISTS iccid;
-- +goose StatementEnd
