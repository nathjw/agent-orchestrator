-- +goose Up
ALTER TABLE conversation_messages ADD COLUMN message_metadata_json TEXT NOT NULL DEFAULT '';
ALTER TABLE coordination_work_requests ADD COLUMN message_metadata_json TEXT NOT NULL DEFAULT '';
ALTER TABLE reports ADD COLUMN message_metadata_json TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE reports DROP COLUMN message_metadata_json;
ALTER TABLE coordination_work_requests DROP COLUMN message_metadata_json;
ALTER TABLE conversation_messages DROP COLUMN message_metadata_json;
