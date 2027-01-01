-- +goose Up
ALTER TABLE automations ADD COLUMN compact_after_success BOOLEAN NOT NULL DEFAULT FALSE CHECK(NOT compact_after_success OR continue_conversation);
ALTER TABLE automation_versions ADD COLUMN compact_after_success BOOLEAN NOT NULL DEFAULT FALSE CHECK(NOT compact_after_success OR continue_conversation);
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation, compact_after_success
FROM automations;

-- +goose Down
CREATE TABLE compaction_guard(n INTEGER CHECK(n=0));
INSERT INTO compaction_guard SELECT count(*) FROM automation_versions WHERE compact_after_success;
DROP TABLE compaction_guard;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation
FROM automations;
ALTER TABLE automation_versions DROP COLUMN compact_after_success;
ALTER TABLE automations DROP COLUMN compact_after_success;
