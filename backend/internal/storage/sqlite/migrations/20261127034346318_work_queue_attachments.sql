-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN attachments_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(attachments_json) AND json_type(attachments_json) = 'array');

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN attachments_json;
