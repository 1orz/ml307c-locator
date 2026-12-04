-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS postgis;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS timescaledb;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS pgcrypto;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS citext;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE tenants (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid       UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  name       TEXT NOT NULL,
  status     TEXT NOT NULL DEFAULT 'active',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
-- tenant_id NULL => platform-level user (superadmin). role superadmin is cross-tenant.
CREATE TABLE users (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid          UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  tenant_id     BIGINT REFERENCES tenants(id) ON DELETE CASCADE,
  email         CITEXT NOT NULL UNIQUE,
  name          TEXT,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL CHECK (role IN ('superadmin','admin','operator','viewer')),
  status        TEXT NOT NULL DEFAULT 'active',
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_users_tenant ON users(tenant_id);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TABLE refresh_tokens (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TIMESTAMPTZ NOT NULL,
  revoked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_refresh_user ON refresh_tokens(user_id);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE device_groups (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id  BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, name)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE devices (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid          UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  tenant_id     BIGINT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  group_id      BIGINT REFERENCES device_groups(id) ON DELETE SET NULL,
  sn            TEXT NOT NULL UNIQUE,
  password_hash TEXT,
  imei          TEXT,
  name          TEXT,
  scenario      TEXT CHECK (scenario IN ('asset','elderly','child','other')),
  status        TEXT NOT NULL DEFAULT 'provisioned',
  online        BOOLEAN NOT NULL DEFAULT false,
  last_seen_at  TIMESTAMPTZ,
  armed         BOOLEAN NOT NULL DEFAULT false,
  last_fix_ts   TIMESTAMPTZ,
  last_fix_geom geography(Point,4326),
  last_fix_type TEXT,
  last_battery  SMALLINT,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_devices_tenant ON devices(tenant_id);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_devices_geom ON devices USING GIST(last_fix_geom);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_devices_online ON devices(tenant_id) WHERE online;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TYPE fix_kind AS ENUM ('2d','3d');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TABLE locations (
  device_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  ts        TIMESTAMPTZ NOT NULL,
  fix       fix_kind NOT NULL,
  geom      geography(Point,4326) NOT NULL,
  alt REAL, spd REAL, cog REAL, sat SMALLINT, hdop REAL, ag BOOLEAN,
  PRIMARY KEY (device_id, ts)
);
-- +goose StatementEnd
-- +goose StatementBegin
SELECT create_hypertable('locations','ts', chunk_time_interval => INTERVAL '1 day');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_loc_tenant_ts ON locations (tenant_id, ts DESC);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_loc_geom ON locations USING GIST (geom);
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE locations SET (timescaledb.compress,
  timescaledb.compress_segmentby='device_id',
  timescaledb.compress_orderby='ts DESC');
-- +goose StatementEnd
-- +goose StatementBegin
SELECT add_compression_policy('locations', INTERVAL '7 days');
-- +goose StatementEnd
-- +goose StatementBegin
SELECT add_retention_policy('locations', INTERVAL '180 days');
-- +goose StatementEnd

-- +goose StatementBegin
CREATE MATERIALIZED VIEW locations_1m WITH (timescaledb.continuous) AS
SELECT device_id, tenant_id, time_bucket('1 minute', ts) AS bucket,
       last(geom,ts) AS geom, last(spd,ts) AS spd, last(cog,ts) AS cog
FROM locations
GROUP BY device_id, tenant_id, time_bucket('1 minute', ts)
WITH NO DATA;
-- +goose StatementEnd
-- +goose StatementBegin
SELECT add_continuous_aggregate_policy('locations_1m',
  start_offset => INTERVAL '3 hours', end_offset => INTERVAL '1 minute',
  schedule_interval => INTERVAL '5 minutes');
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE telemetry (
  device_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  ts        TIMESTAMPTZ NOT NULL,
  battery SMALLINT, csq SMALLINT, rsrp SMALLINT, rssi SMALLINT, snr SMALLINT,
  operator TEXT, net TEXT, ip TEXT, apn TEXT, cell JSONB, sim JSONB,
  PRIMARY KEY (device_id, ts)
);
-- +goose StatementEnd
-- +goose StatementBegin
SELECT create_hypertable('telemetry','ts', chunk_time_interval => INTERVAL '1 day');
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE device_config_desired (
  device_id  BIGINT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  ts BIGINT NOT NULL, loc INT, status INT, move BOOLEAN, agnss INT,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TABLE device_config_reported (
  device_id  BIGINT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
  ts BIGINT NOT NULL, loc INT, status INT, move BOOLEAN, agnss INT,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE commands (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  device_id  BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  cmd        TEXT NOT NULL,
  payload    JSONB NOT NULL,
  status     TEXT NOT NULL DEFAULT 'sent',
  sent_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  acked_at   TIMESTAMPTZ,
  ack_payload JSONB
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_cmd_pending ON commands(device_id) WHERE status = 'sent';
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE geofences (
  id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('polygon','circle')),
  geom geometry(Polygon,4326),
  center geometry(Point,4326),
  radius_m REAL,
  trigger TEXT NOT NULL DEFAULT 'both',
  dwell_s INT,
  hysteresis_m REAL NOT NULL DEFAULT 30,
  expected TEXT NOT NULL DEFAULT 'any',
  schedule JSONB,
  enabled BOOLEAN NOT NULL DEFAULT true,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_geofence_geom ON geofences USING GIST(geom);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_geofence_center ON geofences USING GIST(center);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE alerts (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  device_id BIGINT NOT NULL,
  type TEXT NOT NULL,
  severity TEXT NOT NULL DEFAULT 'info',
  geofence_id BIGINT,
  geom geometry(Point,4326),
  ts TIMESTAMPTZ NOT NULL DEFAULT now(),
  context JSONB,
  state TEXT NOT NULL DEFAULT 'open',
  dedup_key TEXT NOT NULL,
  acked_at TIMESTAMPTZ
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_alerts_tenant_ts ON alerts(tenant_id, ts DESC);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_alerts_device_type ON alerts(device_id, type, ts DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS alerts, geofences, commands,
  device_config_reported, device_config_desired, telemetry CASCADE;
-- +goose StatementEnd
-- +goose StatementBegin
DROP MATERIALIZED VIEW IF EXISTS locations_1m CASCADE;
-- +goose StatementEnd
-- +goose StatementBegin
DROP TABLE IF EXISTS locations CASCADE;
-- +goose StatementEnd
-- +goose StatementBegin
DROP TYPE IF EXISTS fix_kind;
-- +goose StatementEnd
-- +goose StatementBegin
DROP TABLE IF EXISTS devices, device_groups, refresh_tokens, users, tenants CASCADE;
-- +goose StatementEnd
