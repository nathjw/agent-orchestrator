-- +goose Up
ALTER TABLE task_groups ADD COLUMN max_cost_usd INTEGER CHECK(max_cost_usd BETWEEN 0 AND 1000000000);
ALTER TABLE task_groups ADD COLUMN cost_held BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE task_groups ADD COLUMN resume_required BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE task_groups ADD COLUMN breach_id TEXT NOT NULL DEFAULT '';

-- One receipt per root, independent of any individual task limit or operation.
CREATE TABLE task_group_stops (
 task_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE RESTRICT,
 group_id TEXT NOT NULL REFERENCES task_groups(id),
 breach_id TEXT NOT NULL,
 pending BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX task_group_pending ON task_group_stops(group_id,pending);

-- Survive queue recovery after a human releases the budget. Only a new
-- controller generation is eligible for automatic restoration.
CREATE TABLE budget_stopped_agents (
 session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 runtime_launch_id TEXT NOT NULL,
 controller_generation TEXT NOT NULL,
 breach_id TEXT NOT NULL
);

CREATE VIEW task_cost_holds AS
 SELECT task_id FROM task_cost_limits WHERE reached
 UNION ALL
 SELECT m.task_id FROM task_group_memberships m JOIN task_groups g ON m.group_id=g.id
 WHERE g.cost_held OR g.resume_required;

-- +goose StatementBegin
CREATE TRIGGER task_group_shutdown_progress AFTER UPDATE OF pending ON task_group_stops BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('sessionId',id,'taskGroupsChanged',json('true')),datetime('now')
 FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_group_hold_changed AFTER UPDATE OF cost_held,resume_required ON task_groups
WHEN NEW.cost_held<>OLD.cost_held OR NEW.resume_required<>OLD.resume_required BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT NEW.project_id,task_id,'session_updated',json_object('sessionId',task_id),datetime('now')
 FROM task_group_memberships WHERE group_id=NEW.id;
END;
-- +goose StatementEnd

-- A group can reach zero before any lead exists. Allow a project-scoped
-- needs-input notice with a specific group breach identity.
ALTER TABLE notifications RENAME TO previous_notifications;
CREATE TABLE "notifications" (
    id TEXT PRIMARY KEY,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    pr_url TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL CHECK (type IN (
        'needs_input', 'ready_to_merge', 'pr_merged', 'pr_closed_unmerged',
        'review_completed', 'review_changes_requested', 'work_queue_start_failed', 'work_queue_failed'
    )),
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unread' CHECK (status IN ('read', 'unread')),
    created_at TIMESTAMP NOT NULL,
    resolved_at TIMESTAMP,
    dismissed_at TIMESTAMP,
    source_key TEXT NOT NULL DEFAULT '',
    CHECK (type IN ('work_queue_start_failed', 'work_queue_failed') OR (type='needs_input' AND project_id IS NOT NULL AND source_key LIKE 'group-cost:%') OR session_id IS NOT NULL),
    CHECK (type NOT IN ('work_queue_start_failed', 'work_queue_failed') OR (project_id IS NOT NULL AND source_key <> ''))
);
INSERT INTO notifications SELECT * FROM previous_notifications;
DROP TABLE previous_notifications;
CREATE INDEX idx_notifications_history
    ON notifications(created_at DESC, id DESC);

CREATE INDEX idx_notifications_live_history
    ON notifications(created_at DESC, id DESC) WHERE dismissed_at IS NULL;

CREATE UNIQUE INDEX idx_notifications_open_dedupe
    ON notifications(session_id, type, pr_url)
    WHERE source_key = '' AND (status = 'unread' OR resolved_at IS NULL);

CREATE UNIQUE INDEX idx_notifications_source_dedupe
    ON notifications(source_key) WHERE source_key <> '';

CREATE INDEX idx_notifications_status_history
    ON notifications(status, created_at DESC, id DESC);

CREATE INDEX idx_notifications_unresolved
    ON notifications(resolved_at, created_at DESC, id DESC);

-- +goose Down
DELETE FROM notifications WHERE source_key LIKE 'group-cost:%';
ALTER TABLE notifications RENAME TO previous_notifications;
CREATE TABLE "notifications" (
    id TEXT PRIMARY KEY,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    pr_url TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL CHECK (type IN (
        'needs_input', 'ready_to_merge', 'pr_merged', 'pr_closed_unmerged',
        'review_completed', 'review_changes_requested', 'work_queue_start_failed', 'work_queue_failed'
    )),
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unread' CHECK (status IN ('read', 'unread')),
    created_at TIMESTAMP NOT NULL,
    resolved_at TIMESTAMP,
    dismissed_at TIMESTAMP,
    source_key TEXT NOT NULL DEFAULT '',
    CHECK (type IN ('work_queue_start_failed', 'work_queue_failed') OR session_id IS NOT NULL),
    CHECK (type NOT IN ('work_queue_start_failed', 'work_queue_failed') OR (project_id IS NOT NULL AND source_key <> ''))
);
INSERT INTO notifications SELECT * FROM previous_notifications;
DROP TABLE previous_notifications;
CREATE INDEX idx_notifications_history
    ON notifications(created_at DESC, id DESC);

CREATE INDEX idx_notifications_live_history
    ON notifications(created_at DESC, id DESC) WHERE dismissed_at IS NULL;

CREATE UNIQUE INDEX idx_notifications_open_dedupe
    ON notifications(session_id, type, pr_url)
    WHERE source_key = '' AND (status = 'unread' OR resolved_at IS NULL);

CREATE UNIQUE INDEX idx_notifications_source_dedupe
    ON notifications(source_key) WHERE source_key <> '';

CREATE INDEX idx_notifications_status_history
    ON notifications(status, created_at DESC, id DESC);

CREATE INDEX idx_notifications_unresolved
    ON notifications(resolved_at, created_at DESC, id DESC);
DROP TRIGGER task_group_hold_changed;
DROP TRIGGER task_group_shutdown_progress;
DROP VIEW task_cost_holds;
DROP TABLE budget_stopped_agents;
DROP TABLE task_group_stops;
ALTER TABLE task_groups DROP COLUMN breach_id;
ALTER TABLE task_groups DROP COLUMN resume_required;
ALTER TABLE task_groups DROP COLUMN cost_held;
ALTER TABLE task_groups DROP COLUMN max_cost_usd;
