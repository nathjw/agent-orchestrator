-- +goose Up
-- Look up the latest timestamp and sum revisions from the same narrow index.
-- Avoid fetching message bodies and activity details during unchanged sweeps.
CREATE INDEX search_message_stamps ON conversation_messages(conversation_id, updated_at, revision);
CREATE INDEX search_activity_stamps ON conversation_activities(conversation_id, updated_at, revision);

-- +goose Down
DROP INDEX search_activity_stamps;
DROP INDEX search_message_stamps;
