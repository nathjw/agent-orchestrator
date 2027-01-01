-- +goose Up
ALTER TABLE automations ADD COLUMN draft_grant TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_versions ADD COLUMN draft_grant TEXT NOT NULL DEFAULT '';
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation, compact_after_success, draft_grant
FROM automations;

ALTER TABLE work_queue_items ADD COLUMN raised_by_run_id TEXT NOT NULL DEFAULT '';

-- Independent of item/session retention. A retry belongs to the first occurrence.
CREATE TABLE automation_draft_receipts (
    host_id TEXT NOT NULL,
    automation_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    original_run_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    lane_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    item_id TEXT PRIMARY KEY,
    created_at TIMESTAMP NOT NULL,
    UNIQUE(original_run_id,request_id),
    UNIQUE(original_run_id,fingerprint)
);
CREATE INDEX automation_draft_volume ON automation_draft_receipts(automation_id,created_at);
CREATE INDEX automation_draft_run ON automation_draft_receipts(run_id);
-- +goose StatementBegin
CREATE TRIGGER immutable_automation_draft_update BEFORE UPDATE ON automation_draft_receipts
BEGIN
    SELECT RAISE(ABORT,'immutable automation draft receipt');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER immutable_automation_draft_delete BEFORE DELETE ON automation_draft_receipts
BEGIN
    SELECT RAISE(ABORT,'immutable automation draft receipt');
END;
-- +goose StatementEnd

-- +goose Down
CREATE TABLE draft_guard(n INTEGER CHECK(n=0));
INSERT INTO draft_guard SELECT count(*) FROM automation_versions WHERE draft_grant<>'';
INSERT INTO draft_guard SELECT count(*) FROM automation_draft_receipts;
DROP TABLE draft_guard;
DROP TABLE automation_draft_receipts;
ALTER TABLE work_queue_items DROP COLUMN raised_by_run_id;
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation, compact_after_success
FROM automations;
ALTER TABLE automation_versions DROP COLUMN draft_grant;
ALTER TABLE automations DROP COLUMN draft_grant;
