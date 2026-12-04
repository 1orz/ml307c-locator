-- +goose Up
-- +goose StatementBegin
ALTER TYPE fix_kind ADD VALUE IF NOT EXISTS 'lbs';
-- +goose StatementEnd

-- +goose Down
-- PostgreSQL cannot drop an enum value; nothing to revert.
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
