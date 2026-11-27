-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN category TEXT NOT NULL DEFAULT 'other'
    CHECK (category IN ('feature', 'bug', 'chore', 'other'));

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN category;
