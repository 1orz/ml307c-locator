-- +goose Up
-- Power-save policy on the device config channel (desired + reported), mirroring
-- the firmware loc_cfg fields: pm profile + RTC wake period / sleep window.
--   pm   : 0=always-on(P0) 1=duty-cycle(P1 periodic wake) 2=window(P1 during [w0,w1))
--   wake : duty-cycle auto-wake period in seconds
--   w0/w1: sleep window start/end, minutes-of-day [0,1439] (UTC)
-- All nullable so "set only some fields" keeps working like loc/status/move/agnss.
-- +goose StatementBegin
ALTER TABLE device_config_desired
  ADD COLUMN pm   INT,
  ADD COLUMN wake INT,
  ADD COLUMN w0   INT,
  ADD COLUMN w1   INT;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_config_reported
  ADD COLUMN pm   INT,
  ADD COLUMN wake INT,
  ADD COLUMN w0   INT,
  ADD COLUMN w1   INT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE device_config_desired
  DROP COLUMN IF EXISTS pm,
  DROP COLUMN IF EXISTS wake,
  DROP COLUMN IF EXISTS w0,
  DROP COLUMN IF EXISTS w1;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_config_reported
  DROP COLUMN IF EXISTS pm,
  DROP COLUMN IF EXISTS wake,
  DROP COLUMN IF EXISTS w0,
  DROP COLUMN IF EXISTS w1;
-- +goose StatementEnd
