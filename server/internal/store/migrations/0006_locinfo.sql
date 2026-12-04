-- +goose Up
-- Latest auxiliary-positioning detail (cell towers / wifi APs) per device per source.
-- +goose StatementBegin
CREATE TABLE device_locinfo (
  device_id   BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  src         TEXT NOT NULL,           -- cell | wifi
  ts          BIGINT NOT NULL,
  payload     JSONB NOT NULL,          -- full locinfo message (cells[]/aps[] + gps snapshot)
  received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (device_id, src)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS device_locinfo;
-- +goose StatementEnd
