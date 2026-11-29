-- +goose Up
ALTER TABLE receipts ADD COLUMN source_id TEXT;

-- +goose Down
ALTER TABLE receipts DROP COLUMN source_id;
