-- +goose Up
-- Business metadata for devices (fleet/asset management) + hierarchical groups.
-- +goose StatementBegin
ALTER TABLE devices
  ADD COLUMN owner      TEXT,   -- responsible person / contact name
  ADD COLUMN contact    TEXT,   -- phone / contact detail
  ADD COLUMN plate      TEXT,   -- vehicle plate number
  ADD COLUMN driver     TEXT,   -- assigned driver
  ADD COLUMN icon       TEXT,   -- marker icon key (e.g. car/person/asset)
  ADD COLUMN note       TEXT,   -- free-form note
  ADD COLUMN sim_expiry DATE;   -- SIM plan expiry (for renewal reminders)
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE device_groups
  ADD COLUMN parent_id BIGINT REFERENCES device_groups(id) ON DELETE SET NULL;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_device_groups_parent ON device_groups(parent_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_device_groups_parent;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_groups DROP COLUMN IF EXISTS parent_id;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE devices
  DROP COLUMN IF EXISTS owner,
  DROP COLUMN IF EXISTS contact,
  DROP COLUMN IF EXISTS plate,
  DROP COLUMN IF EXISTS driver,
  DROP COLUMN IF EXISTS icon,
  DROP COLUMN IF EXISTS note,
  DROP COLUMN IF EXISTS sim_expiry;
-- +goose StatementEnd
