-- +goose Up
-- Per (geofence, device) enter/exit state machine, consulted on every fix.
-- +goose StatementBegin
CREATE TABLE geofence_state (
  geofence_id BIGINT NOT NULL REFERENCES geofences(id) ON DELETE CASCADE,
  device_id   BIGINT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  inside      BOOLEAN NOT NULL,
  since       TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (geofence_id, device_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS geofence_state;
-- +goose StatementEnd
