-- +goose Up
-- Operation audit trail: who did what mutating action, when, from where.
-- Populated automatically by an API middleware for every authenticated write.
-- +goose StatementBegin
CREATE TABLE audit_logs (
  id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id BIGINT,
  actor_id  BIGINT REFERENCES users(id) ON DELETE SET NULL,
  method    TEXT NOT NULL,
  path      TEXT NOT NULL,
  status    INT NOT NULL,
  ip        TEXT,
  ts        TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_audit_tenant_ts ON audit_logs(tenant_id, ts DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS audit_logs CASCADE;
-- +goose StatementEnd
