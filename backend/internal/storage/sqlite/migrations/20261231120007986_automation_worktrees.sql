-- +goose Up
-- Replace only the target column. Its previous CHECK excludes worktrees.
-- Preserve projects, immutable versions and all session/run foreign keys.
DROP TRIGGER IF EXISTS automation_target_insert;
DROP TRIGGER IF EXISTS automation_target_update;
DROP TRIGGER automation_owner_delete;
DROP TRIGGER automation_pause;
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
ALTER TABLE automations DROP COLUMN target;
ALTER TABLE automations ADD COLUMN target TEXT NOT NULL DEFAULT 'project';
UPDATE automations SET target='standalone' WHERE project_id IS NULL;
-- +goose StatementBegin
CREATE TRIGGER automation_target_insert BEFORE INSERT ON automations
WHEN NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL OR NEW.target='worktree' AND NEW.project_id IS NOT NULL)
     AND NEW.automation_worker AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.model<>'' AND NEW.effort<>'' AND NEW.mode='' AND NEW.account_id<>'')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER automation_target_update BEFORE UPDATE ON automations
WHEN NEW.target<>OLD.target OR NEW.project_id IS NOT OLD.project_id OR NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL OR NEW.target='worktree' AND NEW.project_id IS NOT NULL)
     AND NEW.automation_worker AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.model<>'' AND NEW.effort<>'' AND NEW.mode='' AND NEW.account_id<>'')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, automation_worker, account_id, target
FROM automations;
-- +goose StatementBegin
CREATE TRIGGER automation_version_insert AFTER INSERT ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_version_update AFTER UPDATE OF revision ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

ALTER TABLE automation_runs ADD COLUMN worktree_project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_runs ADD COLUMN repository_pins TEXT NOT NULL DEFAULT '';
-- +goose StatementBegin
CREATE TRIGGER automation_pause AFTER UPDATE OF enabled ON automations
WHEN NEW.target IN ('standalone','worktree') AND OLD.enabled AND NOT NEW.enabled BEGIN
    UPDATE automation_runs SET held=TRUE, status='pending', claimed_at=NULL,
        lease_expires_at=NULL, updated_at=NEW.updated_at
    WHERE automation_id=NEW.id AND status IN ('pending','spawning')
        AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);
END;
-- +goose StatementEnd

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN OLD.automation_worker AND EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id AND (standalone OR worktree_project_id<>'') AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd

-- Prevent a project deletion cascade from erasing the only recovery record.
-- +goose StatementBegin
CREATE TRIGGER automation_worktree_active BEFORE DELETE ON automation_runs
WHEN OLD.worktree_project_id<>'' AND OLD.status IN ('spawning','running') BEGIN
    SELECT RAISE(ABORT,'worktree automation still active');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER automation_worktree_active;
-- Refuse to lose worktree history.
ALTER TABLE automations ADD COLUMN downgrade_guard INTEGER CHECK (target<>'worktree');
ALTER TABLE automations DROP COLUMN downgrade_guard;
DROP TRIGGER automation_target_insert;
DROP TRIGGER automation_target_update;
DROP TRIGGER automation_owner_delete;
DROP TRIGGER automation_pause;
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
ALTER TABLE automations DROP COLUMN target;
ALTER TABLE automation_runs DROP COLUMN repository_pins;
ALTER TABLE automation_runs DROP COLUMN worktree_project_id;
ALTER TABLE automations ADD COLUMN target TEXT NOT NULL DEFAULT 'project';
UPDATE automations SET target='standalone' WHERE project_id IS NULL;
-- +goose StatementBegin
CREATE TRIGGER automation_target_insert BEFORE INSERT ON automations
WHEN NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL)
     AND NEW.automation_worker AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.model<>'' AND NEW.effort<>'' AND NEW.mode='' AND NEW.account_id<>'')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER automation_target_update BEFORE UPDATE ON automations
WHEN NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL)
     AND NEW.automation_worker AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.model<>'' AND NEW.effort<>'' AND NEW.mode='' AND NEW.account_id<>'')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, automation_worker, account_id, target
FROM automations;
-- +goose StatementBegin
CREATE TRIGGER automation_version_insert AFTER INSERT ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_version_update AFTER UPDATE OF revision ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_pause AFTER UPDATE OF enabled ON automations
WHEN NEW.target='standalone' AND OLD.enabled AND NOT NEW.enabled BEGIN
    UPDATE automation_runs SET held=TRUE, status='pending', claimed_at=NULL,
        lease_expires_at=NULL, updated_at=NEW.updated_at
    WHERE automation_id=NEW.id AND status IN ('pending','spawning')
        AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);
END;
-- +goose StatementEnd

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN OLD.automation_worker AND EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id AND standalone AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd
