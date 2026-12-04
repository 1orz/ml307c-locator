-- +goose Up
-- Per-tenant plan + quota. A limit of 0 means "unlimited".
-- +goose StatementBegin
ALTER TABLE tenants
  ADD COLUMN plan        TEXT NOT NULL DEFAULT 'standard',
  ADD COLUMN max_devices INT  NOT NULL DEFAULT 0,
  ADD COLUMN max_users   INT  NOT NULL DEFAULT 0;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE tenants
  DROP COLUMN IF EXISTS plan,
  DROP COLUMN IF EXISTS max_devices,
  DROP COLUMN IF EXISTS max_users;
-- +goose StatementEnd
