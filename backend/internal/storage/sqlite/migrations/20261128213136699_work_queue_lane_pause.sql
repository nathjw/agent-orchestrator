-- +goose Up
ALTER TABLE work_queue_lanes ADD COLUMN paused BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE work_queue_lanes DROP COLUMN paused;
