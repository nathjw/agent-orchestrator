-- +goose Up
-- Opt in at creation only. Old definitions and already materialized versions
-- keep their existing launch semantics.
ALTER TABLE automations ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (automation_worker IN (0,1) AND (NOT automation_worker OR kind='worker'));
ALTER TABLE automation_versions ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, automation_worker
FROM automations;

-- Deleting a schedule clears automation_run_id. Never promote a surviving
-- worker to an ordinary project principal when that happens.
ALTER TABLE sessions ADD COLUMN automation_worker BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (automation_worker IN (0,1) AND (NOT automation_worker OR
        (kind='worker' AND task_parent_id IS NULL AND session_mode='chat'
         AND task_type='planning' AND NOT use_memories AND NOT auto_review_enabled
         AND NOT auto_inject_review AND NOT auto_inject_ci)));

-- An invocation has its own lifecycle and cannot be reopened as a task.
DROP TRIGGER tasks_session_insert;
-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' AND NOT NEW.automation_worker BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER tasks_session_insert;
-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd
ALTER TABLE sessions DROP COLUMN automation_worker;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at
FROM automations;
ALTER TABLE automation_versions DROP COLUMN automation_worker;
ALTER TABLE automations DROP COLUMN automation_worker;
