-- Independent supporting reviewers retain their own runtime and native history.
-- +goose NO TRANSACTION
-- +goose Up
-- +goose StatementBegin
PRAGMA foreign_keys=OFF;
PRAGMA legacy_alter_table=ON;
BEGIN IMMEDIATE;
CREATE TABLE review_next (
 id TEXT PRIMARY KEY,
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES projects(id),
 harness TEXT NOT NULL,
 pr_url TEXT NOT NULL DEFAULT '',
 reviewer_handle_id TEXT NOT NULL DEFAULT '',
 agent_session_id TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMP NOT NULL,
 updated_at TIMESTAMP NOT NULL,
 reviewer_activity_state TEXT NOT NULL DEFAULT '',
 reviewer_launch_id TEXT NOT NULL DEFAULT '',
 interface_mode TEXT NOT NULL DEFAULT 'tui' CHECK(interface_mode IN ('tui','chat')),
 provider_conversation_id TEXT NOT NULL DEFAULT '',
 controller_generation TEXT NOT NULL DEFAULT '',
 controller_error TEXT NOT NULL DEFAULT '',
 is_archived BOOLEAN NOT NULL DEFAULT FALSE,
 slot TEXT NOT NULL DEFAULT '',
 agent_config_json TEXT NOT NULL DEFAULT '{}',
 UNIQUE(session_id, harness, slot)
);
INSERT INTO review_next (id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, created_at, updated_at, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived) SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, created_at, updated_at, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived FROM review;
DROP TABLE review;
ALTER TABLE review_next RENAME TO review;
CREATE TRIGGER review_conversation_branch_root_provider_update
AFTER UPDATE OF provider_conversation_id ON review
WHEN OLD.provider_conversation_id = '' AND NEW.provider_conversation_id <> ''
BEGIN
    UPDATE conversation_branches
    SET provider_conversation_id = NEW.provider_conversation_id
    WHERE parent_branch_id IS NULL AND provider_conversation_id = ''
      AND id IN (SELECT active_branch_id FROM conversations WHERE current_review_id = NEW.id);
END;


ALTER TABLE review_run ADD COLUMN parent_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE review_run ADD COLUMN panel_snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE review_run ADD COLUMN panel_dispatched BOOLEAN NOT NULL DEFAULT FALSE;
DROP INDEX idx_review_run_session_pr_sha_harness;
CREATE UNIQUE INDEX idx_review_run_session_pr_sha_harness ON review_run(session_id, pr_url, target_sha, harness)
 WHERE target_sha != '' AND status = 'running' AND parent_run_id = '';
CREATE INDEX idx_review_run_parent ON review_run(parent_run_id) WHERE parent_run_id != '';
COMMIT;
PRAGMA legacy_alter_table=OFF;
PRAGMA foreign_keys=ON;
-- +goose StatementEnd

-- +goose Down
-- Panel history cannot be collapsed into the previous per-harness identity.
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
