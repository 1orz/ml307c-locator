-- +goose Up
-- device_groups: external uuid for the API
-- +goose StatementBegin
ALTER TABLE device_groups ADD COLUMN uuid UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE;
-- +goose StatementEnd

-- geofences: external uuid + scope (device | group | tenant-wide)
-- +goose StatementBegin
ALTER TABLE geofences ADD COLUMN uuid UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE geofences ADD COLUMN device_id BIGINT REFERENCES devices(id) ON DELETE CASCADE;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE geofences ADD COLUMN group_id BIGINT REFERENCES device_groups(id) ON DELETE CASCADE;
-- +goose StatementEnd
-- scope: at most one of device_id / group_id (neither = tenant-wide)
-- +goose StatementBegin
ALTER TABLE geofences ADD CONSTRAINT geofence_scope_chk
  CHECK ((device_id IS NOT NULL)::int + (group_id IS NOT NULL)::int <= 1);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_geofence_device ON geofences(device_id) WHERE device_id IS NOT NULL;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_geofence_group ON geofences(group_id) WHERE group_id IS NOT NULL;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_geofence_tenant_enabled ON geofences(tenant_id) WHERE enabled;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_geofence_device, idx_geofence_group, idx_geofence_tenant_enabled;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE geofences DROP CONSTRAINT IF EXISTS geofence_scope_chk;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE geofences DROP COLUMN IF EXISTS device_id, DROP COLUMN IF EXISTS group_id, DROP COLUMN IF EXISTS uuid;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE device_groups DROP COLUMN IF EXISTS uuid;
-- +goose StatementEnd
