-- +goose Up
-- Web Push (VAPID) browser subscriptions, one row per browser/device per user.
-- +goose StatementBegin
CREATE TABLE push_subscriptions (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  tenant_id  BIGINT REFERENCES tenants(id) ON DELETE CASCADE,
  endpoint   TEXT NOT NULL UNIQUE,
  p256dh     TEXT NOT NULL,
  auth       TEXT NOT NULL,
  ua         TEXT,
  fail_count INT NOT NULL DEFAULT 0,
  last_ok_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_push_tenant ON push_subscriptions(tenant_id);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_push_user ON push_subscriptions(user_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS push_subscriptions CASCADE;
-- +goose StatementEnd
