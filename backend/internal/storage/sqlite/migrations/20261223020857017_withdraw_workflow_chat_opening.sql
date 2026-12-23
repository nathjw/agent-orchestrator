-- +goose Up
-- Holds and cancellations can finish a bound spawn without going through
-- the sender. Release only its own never-dispatched opening, even on restart.
-- +goose StatementBegin
CREATE TRIGGER withdraw_workflow_chat_opening
AFTER UPDATE OF phase ON coordination_work_requests
WHEN NEW.operation='spawn' AND NEW.phase='finished'
 AND NEW.outcome IN ('cancelled','interrupted','failed')
 AND NEW.dispatch_started_at IS NULL AND NEW.accepted_at IS NULL
BEGIN
 DELETE FROM workflow_chat_openings
 WHERE root=NEW.target_session_id
 AND EXISTS (SELECT 1 FROM workflow_owners o
             WHERE o.root=NEW.target_session_id AND o.request_id=NEW.id);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER withdraw_workflow_chat_opening;
