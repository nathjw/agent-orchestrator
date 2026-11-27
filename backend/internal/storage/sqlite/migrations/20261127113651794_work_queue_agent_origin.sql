-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN raised_by_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE work_queue_items ADD COLUMN raised_by_name TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN raised_by_name;
ALTER TABLE work_queue_items DROP COLUMN raised_by_session_id;
