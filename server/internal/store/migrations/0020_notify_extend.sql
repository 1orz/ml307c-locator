-- +goose Up
-- Extend notify channels: SMS / Email / Web Push types, per-type JSON config,
-- and per-channel quiet-hours (Do-Not-Disturb) window.
-- +goose StatementBegin
ALTER TABLE notify_channels DROP CONSTRAINT IF EXISTS notify_channels_type_check;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE notify_channels
  ADD CONSTRAINT notify_channels_type_check
  CHECK (type IN ('feishu','webhook','sms','email','webpush'));
-- +goose StatementEnd
-- +goose StatementBegin
-- url is only meaningful for feishu/webhook; sms/email/webpush carry settings in config.
ALTER TABLE notify_channels ALTER COLUMN url DROP NOT NULL;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE notify_channels
  ADD COLUMN config      JSONB,   -- type-specific: sms {access_key_id,...,phones[]}, email {recipients[]}
  ADD COLUMN quiet_start TEXT,    -- "HH:MM" local start of DND window (NULL = none)
  ADD COLUMN quiet_end   TEXT,    -- "HH:MM" local end of DND window
  ADD COLUMN quiet_tz    TEXT;    -- IANA tz for the window, e.g. Asia/Shanghai
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE notify_channels
  DROP COLUMN IF EXISTS config,
  DROP COLUMN IF EXISTS quiet_start,
  DROP COLUMN IF EXISTS quiet_end,
  DROP COLUMN IF EXISTS quiet_tz;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE notify_channels DROP CONSTRAINT IF EXISTS notify_channels_type_check;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE notify_channels
  ADD CONSTRAINT notify_channels_type_check CHECK (type IN ('feishu','webhook'));
-- +goose StatementEnd
-- +goose StatementBegin
UPDATE notify_channels SET url = '' WHERE url IS NULL;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE notify_channels ALTER COLUMN url SET NOT NULL;
-- +goose StatementEnd
