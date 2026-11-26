-- +goose Up
-- Standalone sessions have NULL project IDs. Match two NULL owners while
-- retaining the same parent, lifecycle and workspace checks as project tasks.
DROP TRIGGER sessions_task_agent_parent_insert;
-- +goose StatementBegin
CREATE TRIGGER sessions_task_agent_parent_insert BEFORE INSERT ON sessions
WHEN NEW.task_parent_id IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'invalid task agent parent') WHERE NOT EXISTS (
        SELECT 1 FROM sessions p WHERE p.id = NEW.task_parent_id
        AND p.task_parent_id IS NULL AND p.kind = 'worker'
        AND p.project_id IS NEW.project_id AND p.is_terminated = 0 AND p.is_task_preparation = 0
        AND p.provision_state IN ('', 'ready') AND p.workspace_path <> ''
    );
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER sessions_task_agent_parent_insert;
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
