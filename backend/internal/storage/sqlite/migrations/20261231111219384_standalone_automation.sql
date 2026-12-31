-- +goose Up
-- Replace only the FK column. Dropping the parent table would cascade through
-- versions, runs and the surviving sessions' origin links.
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
DROP INDEX idx_automations_project;
ALTER TABLE automations ADD COLUMN project_ref TEXT REFERENCES projects(id) ON DELETE CASCADE;
UPDATE automations SET project_ref = project_id;
ALTER TABLE automations DROP COLUMN project_id;
ALTER TABLE automations RENAME COLUMN project_ref TO project_id;
CREATE INDEX idx_automations_project ON automations(project_id, created_at, id);

ALTER TABLE automations ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN target TEXT NOT NULL DEFAULT 'project' CHECK (
    (target='project' AND project_id IS NOT NULL AND account_id='') OR
    (target='standalone' AND project_id IS NULL AND automation_worker AND kind='worker'
     AND harness<>'' AND model<>'' AND effort<>'' AND mode='' AND account_id<>'')
);
ALTER TABLE automation_versions ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions ADD COLUMN target TEXT NOT NULL DEFAULT 'project';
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

CREATE TABLE automation_requests (
    request_id TEXT PRIMARY KEY,
    fingerprint TEXT NOT NULL,
    response TEXT NOT NULL
) WITHOUT ROWID;

ALTER TABLE automation_runs ADD COLUMN standalone BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automation_runs ADD COLUMN held BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automation_runs ADD COLUMN turn_result TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_runs ADD COLUMN stage TEXT NOT NULL DEFAULT '';

-- Session reservation and pause serialize on the writer. Pending work stays
-- visible in history indefinitely, even after the definition resumes.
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

-- +goose Down
-- Refuse a lossy downgrade when projectless rows exist.
ALTER TABLE automations ALTER COLUMN project_id SET NOT NULL;
DROP TRIGGER automation_owner_delete;
DROP TRIGGER automation_pause;
ALTER TABLE automation_runs DROP COLUMN stage;
ALTER TABLE automation_runs DROP COLUMN turn_result;
ALTER TABLE automation_runs DROP COLUMN held;
ALTER TABLE automation_runs DROP COLUMN standalone;
DROP TABLE automation_requests;
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
ALTER TABLE automation_versions DROP COLUMN target;
ALTER TABLE automation_versions DROP COLUMN account_id;
ALTER TABLE automations DROP COLUMN target;
ALTER TABLE automations DROP COLUMN account_id;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, automation_worker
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
