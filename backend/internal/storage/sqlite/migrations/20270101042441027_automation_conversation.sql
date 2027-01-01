-- +goose Up
ALTER TABLE automations ADD COLUMN continue_conversation BOOLEAN NOT NULL DEFAULT FALSE CHECK(target <> 'project' OR NOT continue_conversation);
ALTER TABLE automations ADD COLUMN checkpoint_conversation TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions ADD COLUMN continue_conversation BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE automation_runs ADD COLUMN conversation_binding TEXT NOT NULL DEFAULT '';
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation
FROM automations;

-- +goose Down
CREATE TABLE conversation_guard(n INTEGER CHECK(n=0));
INSERT INTO conversation_guard SELECT count(*) FROM automation_versions WHERE continue_conversation;
DROP TABLE conversation_guard;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name
FROM automations;
ALTER TABLE automation_runs DROP COLUMN conversation_binding;
ALTER TABLE automation_versions DROP COLUMN continue_conversation;
ALTER TABLE automations DROP COLUMN checkpoint_conversation;
ALTER TABLE automations DROP COLUMN continue_conversation;
