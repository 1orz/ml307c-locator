-- +goose Up
-- Alert triage workflow: assignment, free-form note, and snooze (mute until).
-- +goose StatementBegin
ALTER TABLE alerts
  ADD COLUMN assignee_id  BIGINT REFERENCES users(id) ON DELETE SET NULL,
  ADD COLUMN note         TEXT,
  ADD COLUMN snooze_until TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE alerts
  DROP COLUMN IF EXISTS assignee_id,
  DROP COLUMN IF EXISTS note,
  DROP COLUMN IF EXISTS snooze_until;
-- +goose StatementEnd
