-- +goose Up
DROP TRIGGER sessions_stale_binary_cdc_update;
ALTER TABLE sessions DROP COLUMN stale_binary_switch_failed_at;

-- +goose StatementBegin
CREATE TRIGGER sessions_stale_binary_cdc_update
AFTER UPDATE OF stale_binary_since, stale_binary_launch ON sessions
WHEN OLD.stale_binary_since IS NOT NEW.stale_binary_since
    OR OLD.stale_binary_launch IS NOT NEW.stale_binary_launch
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object('id', NEW.id, 'conversationId',
            (SELECT id FROM conversations WHERE current_session_id = NEW.id LIMIT 1)),
        CURRENT_TIMESTAMP);
END;
-- +goose StatementEnd

-- +goose Down
-- Retired automatic-refresh failures are intentionally not reconstructed.
