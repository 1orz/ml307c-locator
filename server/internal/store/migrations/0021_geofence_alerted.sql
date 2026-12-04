-- +goose Up
-- Track whether the dwell (enter) alert has already fired for the current inside
-- session, so a dwell-gated enter alert fires exactly once per entry.
-- +goose StatementBegin
ALTER TABLE geofence_state ADD COLUMN alerted BOOLEAN NOT NULL DEFAULT false;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE geofence_state DROP COLUMN IF EXISTS alerted;
-- +goose StatementEnd
