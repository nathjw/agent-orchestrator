-- +goose Up
-- Roster state can change without changing the agent's activity or lifecycle.
-- +goose StatementBegin
CREATE TRIGGER task_agent_state_changed
AFTER UPDATE OF task_agent_locked, task_agent_archived, task_agent_stop_pending ON sessions
WHEN NEW.task_parent_id IS NOT NULL AND (
    OLD.task_agent_locked <> NEW.task_agent_locked
    OR OLD.task_agent_archived <> NEW.task_agent_archived
    OR OLD.task_agent_stop_pending <> NEW.task_agent_stop_pending
)
BEGIN
    INSERT INTO change_log(project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object('id', NEW.id, 'taskParentId', NEW.task_parent_id),
        strftime('%Y-%m-%dT%H:%M:%fZ','now'));
END;
-- +goose StatementEnd

-- An existing task may receive its first budget while reported spend is zero.
-- Match the event emitted by task_cost_limit_changed on subsequent edits.
-- +goose StatementBegin
CREATE TRIGGER task_cost_limit_inserted AFTER INSERT ON task_cost_limits
WHEN NEW.max_cost_usd IS NOT NULL
BEGIN
    INSERT INTO change_log(project_id, session_id, event_type, payload, created_at)
    SELECT project_id, id, 'session_updated', json_object('sessionId', id),
        strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM sessions WHERE id = NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER task_cost_limit_inserted;
DROP TRIGGER task_agent_state_changed;
