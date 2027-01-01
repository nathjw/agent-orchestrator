-- +goose Up
ALTER TABLE automations ADD COLUMN checkpoint_name TEXT NOT NULL DEFAULT '' CHECK(target <> 'project' OR checkpoint_name='');
ALTER TABLE automations ADD COLUMN checkpoint_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE automations ADD COLUMN checkpoint_since INTEGER NOT NULL DEFAULT 0;
ALTER TABLE automations ADD COLUMN checkpoint_files TEXT NOT NULL DEFAULT '[]';
ALTER TABLE automation_versions ADD COLUMN checkpoint_name TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_runs ADD COLUMN checkpoint TEXT NOT NULL DEFAULT '';
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name
FROM automations;

-- Only explicitly registered versions are pinned. Neither session deletion
-- nor artifact retention owns these bytes. Multiple names can share a run.
CREATE TABLE automation_checkpoint_files (
    run_id TEXT NOT NULL REFERENCES automation_runs(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    ref TEXT NOT NULL,
    content BLOB NOT NULL CHECK(length(content) BETWEEN 1 AND 262144),
    PRIMARY KEY(run_id,name)
);
-- +goose StatementBegin
CREATE TRIGGER automation_checkpoint_immutable BEFORE UPDATE ON automation_checkpoint_files BEGIN
    SELECT RAISE(ABORT,'checkpoint files are immutable');
END;
-- +goose StatementEnd

-- +goose Down
CREATE TABLE checkpoint_guard(n INTEGER CHECK(n=0));
INSERT INTO checkpoint_guard SELECT count(*) FROM automation_versions WHERE checkpoint_name<>'';
DROP TABLE checkpoint_guard;
DROP TABLE automation_checkpoint_files;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger
FROM automations;
ALTER TABLE automation_runs DROP COLUMN checkpoint;
ALTER TABLE automation_versions DROP COLUMN checkpoint_name;
ALTER TABLE automations DROP COLUMN checkpoint_files;
ALTER TABLE automations DROP COLUMN checkpoint_since;
ALTER TABLE automations DROP COLUMN checkpoint_generation;
ALTER TABLE automations DROP COLUMN checkpoint_name;
