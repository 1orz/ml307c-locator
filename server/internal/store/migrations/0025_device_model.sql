-- +goose Up
-- Multi-model support: each device and each firmware release is tagged with a
-- variant-level model key (e.g. ML307A-GSLN, ML307C-GC). OTA is only allowed when
-- device.model == release.model (enforced server-side) so a 307C can never be
-- pushed a 307A build (which would brick it). topic_base records the MQTT topic
-- cluster a device currently publishes under, so downlink commands go to the right
-- prefix even while models migrate from the shared dev/ml307c_gc namespace.
-- +goose StatementBegin
ALTER TABLE devices           ADD COLUMN IF NOT EXISTS model      TEXT;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE devices           ADD COLUMN IF NOT EXISTS topic_base TEXT;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE firmware_releases ADD COLUMN IF NOT EXISTS model      TEXT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE devices           DROP COLUMN IF EXISTS model;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE devices           DROP COLUMN IF EXISTS topic_base;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE firmware_releases DROP COLUMN IF EXISTS model;
-- +goose StatementEnd
