-- +goose Up
-- Preserve provenance even when the run is detached or its caller disappears.
-- Only creation edges convey ancestry. Sending a message to a task does not.
CREATE TABLE automation_session_origins (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE
);
CREATE VIEW automation_session_parents AS
SELECT id AS child, task_parent_id AS parent FROM sessions WHERE task_parent_id IS NOT NULL
UNION ALL
SELECT s.id, w.caller_session_id FROM sessions s
JOIN coordination_work_requests w ON w.id=substr(s.client_request_id,6)
WHERE s.client_request_id LIKE 'work:%' AND w.operation='spawn'
UNION ALL
SELECT s.id, i.raised_by_session_id FROM sessions s
JOIN work_queue_items i ON i.id=substr(s.client_request_id,length('work:queue-lead-')+1)
WHERE s.client_request_id LIKE 'work:queue-lead-%'
UNION ALL
SELECT fork_session_id, source_session_id FROM session_forks;

-- Older direct spawns have no parent column. Chat stores the attributed
-- opening on the recipient. Native launches reserve it on the sender using
-- OutgoingDeliveryActivityID. Only the upgrade needs to consult history.
WITH RECURSIVE openings(child,parent,metadata) AS (
    SELECT c.session_id,m.sender_session_id,m.message_metadata_json
    FROM conversations c JOIN conversation_messages m ON m.conversation_id=c.id
    WHERE c.scope='session' AND m.role='user' AND m.origin='human' AND m.sender_session_id<>''
    UNION ALL
    -- Project conversations can change owner, so use the recorded emitter.
    SELECT s.id,
           CASE WHEN json_valid(a.detail_json) THEN json_extract(a.detail_json,'$.messageMetadata.emitter.sessionId') END,
           CASE WHEN json_valid(a.detail_json) THEN json_extract(a.detail_json,'$.messageMetadata') END
    FROM sessions s JOIN conversation_activities a
      ON a.id='ao-outgoing:delivery:' || length(s.id) || ':' || s.id || ':spawn:' || s.id
    WHERE a.kind='ao_action'
), creation_edges(child,parent) AS (
    SELECT child,parent FROM automation_session_parents
    UNION ALL
    SELECT root,sender FROM workflow_chat_openings WHERE sender<>''
    UNION ALL
    -- Workflow delivery may use a different client key. The spawn ID in
    -- metadata, sender and recipient must all agree with the creation edge.
    SELECT child,parent FROM openings
    WHERE CASE WHEN json_valid(metadata) THEN
        json_extract(metadata,'$.id')='spawn:' || child
        AND json_extract(metadata,'$.sourceKind')='agent_message'
        AND json_extract(metadata,'$.intent')='task_start_request'
        AND json_extract(metadata,'$.sender.sessionId')=parent
        AND json_extract(metadata,'$.recipient.sessionId')=child
    END
), descendants(id) AS (
    SELECT id FROM sessions WHERE automation_invocation OR automation_run_id IS NOT NULL OR automation_launch_completed
    UNION
    SELECT p.child FROM creation_edges p JOIN descendants d ON d.id=p.parent
)
INSERT INTO automation_session_origins SELECT s.id FROM sessions s JOIN descendants d ON d.id=s.id;

-- A draft can outlive its raiser. Retain only the lineage bit with the item,
-- including drafts already present when the journal is installed.
CREATE TABLE automation_queue_origins (
    item_id TEXT PRIMARY KEY REFERENCES work_queue_items(id) ON DELETE CASCADE
);
INSERT INTO automation_queue_origins
SELECT i.id FROM work_queue_items i JOIN automation_session_origins o ON o.session_id=i.raised_by_session_id;

-- +goose StatementBegin
CREATE TRIGGER automation_queue_origin AFTER INSERT ON work_queue_items
WHEN EXISTS (SELECT 1 FROM automation_session_origins WHERE session_id=NEW.raised_by_session_id)
BEGIN
    INSERT INTO automation_queue_origins VALUES(NEW.id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_session_origin AFTER INSERT ON sessions
WHEN NEW.automation_invocation OR NEW.automation_run_id IS NOT NULL OR NEW.automation_launch_completed
 OR (NEW.client_request_id GLOB 'work:queue-lead-*' AND EXISTS (
    SELECT 1 FROM automation_queue_origins WHERE item_id=substr(NEW.client_request_id,length('work:queue-lead-')+1)
 ))
 OR EXISTS (SELECT 1 FROM automation_session_parents p JOIN automation_session_origins o ON o.session_id=p.parent WHERE p.child=NEW.id)
BEGIN
    INSERT INTO automation_session_origins VALUES(NEW.id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER automation_fork_origin AFTER INSERT ON session_forks
WHEN EXISTS (SELECT 1 FROM automation_session_origins WHERE session_id=NEW.source_session_id)
BEGIN
    INSERT INTO automation_session_origins VALUES(NEW.fork_session_id) ON CONFLICT DO NOTHING;
END;
-- +goose StatementEnd

-- Compact immutable snapshots, independent of session or project cleanup.
CREATE TABLE task_completion_events (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    scope TEXT NOT NULL,
    task_id TEXT NOT NULL,
    epoch INTEGER NOT NULL,
    task_type TEXT NOT NULL,
    reason TEXT NOT NULL,
    automation_origin BOOLEAN NOT NULL,
    completed_at TIMESTAMP NOT NULL,
    UNIQUE(task_id,epoch)
);
CREATE INDEX task_completion_stream ON task_completion_events(scope,sequence);

-- A subscription starts at its save transaction, even with no scheduler
-- running. A second subscriber must not inherit the first one's unread page.
ALTER TABLE automation_subscriptions ADD COLUMN start_after INTEGER NOT NULL DEFAULT 0;
-- +goose StatementBegin
CREATE TRIGGER task_completion_subscribe AFTER INSERT ON automation_subscriptions
WHEN NEW.stream GLOB 'ao.task.completed@*' BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(sequence) FROM task_completion_events WHERE scope=substr(NEW.stream,length('ao.task.completed@')+1)
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_completion_change AFTER UPDATE OF stream ON automation_subscriptions
WHEN NEW.stream<>OLD.stream BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(sequence) FROM task_completion_events
        WHERE NEW.stream GLOB 'ao.task.completed@*' AND scope=substr(NEW.stream,length('ao.task.completed@')+1)
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd

-- The first subscriber can advance the shared cursor past inactive history.
-- Additional subscribers only set their own boundary.
-- +goose StatementBegin
CREATE TRIGGER task_completion_baseline AFTER UPDATE OF start_after ON automation_subscriptions
WHEN NEW.stream GLOB 'ao.task.completed@*' BEGIN
    UPDATE automation_subscriptions SET baseline=FALSE WHERE automation_id=NEW.automation_id;
    UPDATE automation_sources SET cursor=CAST(MAX(CAST(cursor AS INTEGER),NEW.start_after) AS TEXT)
    WHERE stream=NEW.stream AND NOT EXISTS (
        SELECT 1 FROM automation_subscriptions WHERE stream=NEW.stream AND automation_id<>NEW.automation_id
    );
END;
-- +goose StatementEnd

-- Prune only with a committed cursor. Without a listener retain just the head.
-- +goose StatementBegin
CREATE TRIGGER task_completion_observed AFTER UPDATE OF cursor ON automation_sources
WHEN NEW.stream GLOB 'ao.task.completed@*' AND NEW.cursor<>OLD.cursor BEGIN
    DELETE FROM task_completion_events WHERE scope=substr(NEW.stream,length('ao.task.completed@')+1) AND sequence<=CAST(NEW.cursor AS INTEGER);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_completion_idle AFTER INSERT ON task_completion_events
WHEN NOT EXISTS (SELECT 1 FROM automation_subscriptions WHERE stream='ao.task.completed@'||NEW.scope) BEGIN
    DELETE FROM task_completion_events WHERE scope=NEW.scope AND sequence<NEW.sequence;
END;
-- +goose StatementEnd

-- +goose Down
CREATE TABLE task_completion_guard (n INTEGER CHECK(n=0));
INSERT INTO task_completion_guard SELECT count(*) FROM automation_versions WHERE json_extract(NULLIF(event_trigger,''),'$.source')='ao.task.completed';
DROP TABLE task_completion_guard;
DROP TRIGGER task_completion_idle;
DROP TRIGGER task_completion_observed;
DROP TRIGGER task_completion_baseline;
DROP TRIGGER task_completion_change;
DROP TRIGGER task_completion_subscribe;
ALTER TABLE automation_subscriptions DROP COLUMN start_after;
DROP TABLE task_completion_events;
DROP TRIGGER automation_fork_origin;
DROP TRIGGER automation_session_origin;
DROP TRIGGER automation_queue_origin;
DROP TABLE automation_queue_origins;
DROP VIEW automation_session_parents;
DROP TABLE automation_session_origins;
