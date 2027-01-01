-- +goose Up
DROP TRIGGER automation_target_update;
-- +goose StatementBegin
CREATE TRIGGER automation_target_update BEFORE UPDATE ON automations
WHEN ((NEW.target<>OLD.target OR NEW.project_id IS NOT OLD.project_id)
      AND (OLD.target='project' OR NEW.target='project' OR NEW.revision<>OLD.revision+1)) OR NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL OR NEW.target='worktree' AND NEW.project_id IS NOT NULL)
     AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.mode='')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER automation_target_update;
-- +goose StatementBegin
CREATE TRIGGER automation_target_update BEFORE UPDATE ON automations
WHEN NEW.target<>OLD.target OR NEW.project_id IS NOT OLD.project_id OR NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL OR NEW.target='worktree' AND NEW.project_id IS NOT NULL)
     AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.mode='')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
