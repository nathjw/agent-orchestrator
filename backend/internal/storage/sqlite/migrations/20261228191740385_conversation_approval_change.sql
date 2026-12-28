-- +goose Up
-- The open conversation cache is refreshed by session events carrying its ID.
-- +goose StatementBegin
CREATE TRIGGER conversation_approval_cdc_update
AFTER UPDATE OF approval_mode ON conversations
WHEN OLD.approval_mode IS NOT NEW.approval_mode
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, s.id, 'session_updated',
           json_object('id', s.id, 'sessionId', s.id, 'conversationId', NEW.id,
                       'activity', s.activity_state,
                       'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),
           NEW.updated_at
    FROM sessions s WHERE s.id = NEW.current_session_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER conversation_approval_cdc_update;
