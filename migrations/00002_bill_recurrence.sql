-- +goose Up
ALTER TABLE bills ADD COLUMN repeat_months INTEGER NOT NULL DEFAULT 0
    CHECK (repeat_months IN (0, 1, 3));

-- +goose Down
ALTER TABLE bills DROP COLUMN repeat_months;
