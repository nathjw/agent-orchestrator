-- +goose Up
ALTER TABLE review_requests ADD COLUMN brief TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE review_requests DROP COLUMN brief;
