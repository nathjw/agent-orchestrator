-- +goose Up
ALTER TABLE session_interface_transition_messages ADD COLUMN message_intent TEXT NOT NULL DEFAULT '';
ALTER TABLE session_interface_transition_messages ADD COLUMN message_summary TEXT NOT NULL DEFAULT '';
ALTER TABLE session_interface_transition_messages ADD COLUMN message_metadata_json TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE session_interface_transition_messages DROP COLUMN message_metadata_json;
ALTER TABLE session_interface_transition_messages DROP COLUMN message_summary;
ALTER TABLE session_interface_transition_messages DROP COLUMN message_intent;
