-- +goose Up
-- A task agent is a worker subtype. Keeping the original kind constraint avoids
-- rebuilding the heavily referenced sessions table in this private variant.
ALTER TABLE sessions ADD COLUMN task_parent_id TEXT REFERENCES sessions(id) ON DELETE CASCADE;
ALTER TABLE sessions ADD COLUMN task_agent_locked BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN task_agent_archived BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN task_agent_stop_pending BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN task_agent_terminal_output TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN task_agent_terminal_generation TEXT NOT NULL DEFAULT '';
CREATE INDEX sessions_task_parent ON sessions(task_parent_id) WHERE task_parent_id IS NOT NULL;
-- +goose StatementBegin
CREATE TRIGGER sessions_task_agent_parent_insert BEFORE INSERT ON sessions
WHEN NEW.task_parent_id IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'invalid task agent parent') WHERE NOT EXISTS (
        SELECT 1 FROM sessions p WHERE p.id = NEW.task_parent_id
        AND p.task_parent_id IS NULL AND p.kind = 'worker'
        AND p.project_id = NEW.project_id AND p.is_terminated = 0 AND p.is_task_preparation = 0
        AND p.provision_state IN ('', 'ready') AND p.workspace_path <> ''
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER sessions_task_agent_parent_immutable BEFORE UPDATE OF task_parent_id ON sessions
WHEN NEW.task_parent_id IS NOT OLD.task_parent_id
BEGIN
    SELECT RAISE(ABORT, 'task agent parent is immutable');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER sessions_task_agent_parent_immutable;
DROP TRIGGER sessions_task_agent_parent_insert;
DROP INDEX sessions_task_parent;
ALTER TABLE sessions DROP COLUMN task_agent_terminal_generation;
ALTER TABLE sessions DROP COLUMN task_agent_terminal_output;
ALTER TABLE sessions DROP COLUMN task_agent_stop_pending;
ALTER TABLE sessions DROP COLUMN task_agent_archived;
ALTER TABLE sessions DROP COLUMN task_agent_locked;
ALTER TABLE sessions DROP COLUMN task_parent_id;
