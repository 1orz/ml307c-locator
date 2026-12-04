-- +goose Up
-- Outbound notification channels (per tenant) + per-alert delivery ledger for retry/audit.
-- +goose StatementBegin
CREATE TABLE notify_channels (
  id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uuid         UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  tenant_id    BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  type         TEXT NOT NULL CHECK (type IN ('feishu','webhook')),
  url          TEXT NOT NULL,
  secret       TEXT,
  min_severity TEXT NOT NULL DEFAULT 'warning' CHECK (min_severity IN ('info','warning','critical')),
  event_types  TEXT[],
  enabled      BOOLEAN NOT NULL DEFAULT true,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_notify_channels_tenant ON notify_channels(tenant_id) WHERE enabled;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE alert_deliveries (
  alert_id   BIGINT NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
  channel_id BIGINT NOT NULL REFERENCES notify_channels(id) ON DELETE CASCADE,
  status     TEXT NOT NULL DEFAULT 'pending',
  attempts   INT NOT NULL DEFAULT 0,
  last_error TEXT,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (alert_id, channel_id)
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_alert_deliveries_retry ON alert_deliveries(status) WHERE status <> 'sent';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS alert_deliveries, notify_channels CASCADE;
-- +goose StatementEnd
