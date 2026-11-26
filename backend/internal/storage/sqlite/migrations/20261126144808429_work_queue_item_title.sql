-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN title TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN title;
