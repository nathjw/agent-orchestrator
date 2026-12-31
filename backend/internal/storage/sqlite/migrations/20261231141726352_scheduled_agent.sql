-- +goose Up
-- Identify the retired adapter from its immutable provenance, including
-- revisions saved before an edit. Never consult current credentials.
CREATE TABLE retired_automations (id TEXT PRIMARY KEY);
INSERT INTO retired_automations
SELECT id FROM automations WHERE automation_worker AND account_id GLOB 'claude-api-?*'
UNION SELECT automation_id FROM automation_versions WHERE automation_worker AND account_id GLOB 'claude-api-?*';

-- Definition writes, archive/restore and attempt controls cache different
-- envelopes. Include orphaned snapshots of previously deleted schedules.
CREATE TABLE automation_receipts AS
SELECT request_id, coalesce(response ->> '$.id', response ->> '$.automation.id', response ->> '$.run.automationId') AS owner,
       coalesce(response ->> '$.accountId', response ->> '$.automation.accountId') AS account
FROM automation_requests WHERE json_valid(response);
DELETE FROM automation_requests WHERE request_id IN (
    SELECT request_id FROM automation_receipts WHERE owner IN (SELECT id FROM retired_automations)
    OR owner IN (SELECT owner FROM automation_receipts WHERE account GLOB 'claude-api-?*'
                 AND owner NOT IN (SELECT id FROM automations))
    UNION SELECT request_id FROM automation_runs WHERE automation_id IN (SELECT id FROM retired_automations)
);
DROP TABLE automation_receipts;

-- Retain only teardown evidence before the run cascade severs ownership.
-- No FK back to an executable run. A session cannot disappear before the
-- normal cleanup sweep verifies removal and records this generation's release.
CREATE TABLE invocation_cleanup (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE RESTRICT,
    run_id TEXT NOT NULL UNIQUE,
    project_id TEXT NOT NULL,
    session_created_at TIMESTAMP NOT NULL,
    session_generation INTEGER NOT NULL,
    workspace_path TEXT NOT NULL,
    repository_pins TEXT NOT NULL
);
INSERT INTO invocation_cleanup
SELECT s.id, r.id, r.worktree_project_id, s.created_at, s.cleanup_generation, s.workspace_path, r.repository_pins
FROM sessions s JOIN automation_runs r ON s.automation_run_id=r.id
WHERE s.automation_worker AND r.automation_id IN (SELECT id FROM retired_automations)
  AND (r.standalone OR r.worktree_project_id<>'');

-- The old in-process adapter cannot survive daemon shutdown. Preserve
-- history and artifacts, fence detached principals and retire their claims.
UPDATE sessions SET is_terminated=TRUE, activity_state='exited', provision_state='failed'
WHERE automation_worker AND (automation_run_id IS NULL OR automation_run_id IN
    (SELECT id FROM automation_runs WHERE automation_id IN (SELECT id FROM retired_automations)));
UPDATE automation_runs SET status='cancelled' WHERE automation_id IN (SELECT id FROM retired_automations)
    AND status IN ('spawning','running');
DELETE FROM automations WHERE id IN (SELECT id FROM retired_automations);
-- Restore markers are disposable. Never delete the surviving session or its artifacts.
DELETE FROM session_worktrees WHERE session_id IN (
 SELECT id FROM sessions WHERE automation_worker AND automation_run_id IS NULL
);
DROP TABLE retired_automations;

-- Pre-account project workers cannot be replayed as ordinary project tasks.
-- Keep their history. Archive the current definition at a new revision so
-- restore and a subsequent explicit launch choice are both required.
CREATE TABLE isolated_project_runs (id TEXT PRIMARY KEY);
INSERT INTO isolated_project_runs
SELECT r.id FROM automation_runs r JOIN automation_versions v
  ON v.automation_id=r.automation_id AND v.revision=coalesce(r.revision,1)
WHERE v.target='project' AND v.automation_worker AND r.status IN ('pending','spawning','running');
UPDATE sessions SET is_terminated=TRUE, activity_state='exited', provision_state='failed'
WHERE automation_worker AND automation_run_id IN (SELECT id FROM isolated_project_runs);
UPDATE automation_runs SET status='cancelled', stage='cancelled', held=FALSE, hold_on_release=FALSE, stop_requested=FALSE,
    claimed_at=NULL, lease_expires_at=NULL, updated_at=CURRENT_TIMESTAMP, finished_at=CURRENT_TIMESTAMP,
    error_message='The isolated project runner is no longer available'
WHERE id IN (SELECT id FROM isolated_project_runs);
DROP TABLE isolated_project_runs;
UPDATE automations SET enabled=FALSE, archived_at=coalesce(archived_at,CURRENT_TIMESTAMP),
    revision=revision+1, updated_at=CURRENT_TIMESTAMP
WHERE target='project' AND automation_worker;

ALTER TABLE conversation_messages ADD COLUMN assistant_phase TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_runs ADD COLUMN chat_turn_id TEXT NOT NULL DEFAULT '';
DROP TRIGGER tasks_session_insert;
DROP TRIGGER automation_owner_delete;
ALTER TABLE sessions ADD COLUMN automation_invocation BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (automation_invocation IN (0,1) AND (NOT automation_invocation OR
        (kind='worker' AND task_parent_id IS NULL AND session_mode='chat'
         AND task_type='planning' AND NOT auto_review_enabled
         AND NOT auto_inject_review AND NOT auto_inject_ci)));
UPDATE sessions SET automation_invocation=TRUE WHERE automation_worker;
ALTER TABLE sessions DROP COLUMN automation_worker;
-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' AND NOT NEW.automation_invocation BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id
        AND (stop_requested OR (OLD.automation_invocation AND (standalone OR worktree_project_id<>'')))
        AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd

DROP TRIGGER automation_target_insert;
DROP TRIGGER automation_target_update;
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
ALTER TABLE automations DROP COLUMN automation_worker;
ALTER TABLE automations ADD COLUMN approval_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN use_memories BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automations ADD COLUMN memory_scope TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions DROP COLUMN automation_worker;
ALTER TABLE automation_versions ADD COLUMN approval_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions ADD COLUMN use_memories BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automation_versions ADD COLUMN memory_scope TEXT NOT NULL DEFAULT '';
-- +goose StatementBegin
CREATE TRIGGER automation_target_insert BEFORE INSERT ON automations
WHEN NOT (
    (NEW.target='project' AND NEW.project_id IS NOT NULL AND NEW.account_id='') OR
    ((NEW.target='standalone' AND NEW.project_id IS NULL OR NEW.target='worktree' AND NEW.project_id IS NOT NULL)
     AND NEW.kind='worker' AND NEW.harness<>''
     AND NEW.mode='')
) BEGIN
    SELECT RAISE(ABORT,'invalid automation target');
END;
-- +goose StatementEnd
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
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope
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

-- +goose Down
-- Schema rollback cannot resurrect purged definitions. Refuse any database
-- that would give a scheduled Chat or its evidence to the old adapter.
CREATE TABLE scheduled_rollback_guard (n INTEGER CHECK(n=0));
INSERT INTO scheduled_rollback_guard SELECT count(*) FROM automations WHERE target<>'project';
INSERT INTO scheduled_rollback_guard SELECT count(*) FROM automation_versions WHERE target<>'project' OR account_id<>'';
INSERT INTO scheduled_rollback_guard SELECT count(*) FROM sessions WHERE automation_invocation;
DROP TABLE scheduled_rollback_guard;
DROP TABLE invocation_cleanup;

DROP TRIGGER tasks_session_insert;
DROP TRIGGER automation_owner_delete;
ALTER TABLE sessions DROP COLUMN automation_invocation;
ALTER TABLE automation_runs DROP COLUMN chat_turn_id;
ALTER TABLE conversation_messages DROP COLUMN assistant_phase;
ALTER TABLE sessions ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (automation_worker IN (0,1) AND (NOT automation_worker OR
        (kind='worker' AND task_parent_id IS NULL AND session_mode='chat'
         AND task_type='planning' AND NOT use_memories AND NOT auto_review_enabled
         AND NOT auto_inject_review AND NOT auto_inject_ci)));

-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' AND NOT NEW.automation_worker BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id
        AND (stop_requested OR (OLD.automation_worker AND (standalone OR worktree_project_id<>'')))
        AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd

DROP TRIGGER automation_target_insert;
DROP TRIGGER automation_target_update;
DROP TRIGGER automation_version_insert;
DROP TRIGGER automation_version_update;
DROP VIEW automation_config;
ALTER TABLE automations DROP COLUMN approval_mode;
ALTER TABLE automations DROP COLUMN use_memories;
ALTER TABLE automations DROP COLUMN memory_scope;
ALTER TABLE automations ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (automation_worker IN (0,1) AND (NOT automation_worker OR kind='worker'));
ALTER TABLE automation_versions DROP COLUMN approval_mode;
ALTER TABLE automation_versions DROP COLUMN use_memories;
ALTER TABLE automation_versions DROP COLUMN memory_scope;
-- Recreate the original column order used by version triggers.
ALTER TABLE automation_versions DROP COLUMN account_id;
ALTER TABLE automation_versions DROP COLUMN target;
ALTER TABLE automation_versions ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automation_versions ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions ADD COLUMN target TEXT NOT NULL DEFAULT 'project';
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
