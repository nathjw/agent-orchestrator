-- +goose Up
-- +goose StatementBegin
CREATE TRIGGER sessions_task_type_cdc_update
AFTER UPDATE OF task_type ON sessions
WHEN OLD.task_type <> NEW.task_type
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object('id', NEW.id, 'taskType', NEW.task_type), NEW.updated_at);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER sessions_task_type_cdc_update;
