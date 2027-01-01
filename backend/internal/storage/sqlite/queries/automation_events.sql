-- name: GetAutomationSource :one
SELECT * FROM automation_sources WHERE stream=?;

-- name: ActiveAutomationSource :one
SELECT s.* FROM automation_sources s WHERE s.stream=? AND EXISTS (
    SELECT 1 FROM automation_subscriptions b WHERE b.stream=s.stream
) AND NOT EXISTS (
    SELECT 1 FROM automation_checks c JOIN automation_events e ON e.seq=c.event_seq
    WHERE c.reason='' AND e.stream=s.stream
);

-- name: AdvanceAutomationSource :execrows
UPDATE automation_sources SET generation=generation+1, checked_at=sqlc.arg(now),
    failure=sqlc.arg(failure), cursor=sqlc.arg(cursor),
    succeeded_at=CASE WHEN sqlc.arg(failure)='' THEN sqlc.arg(now) ELSE succeeded_at END,
    gaps=gaps+sqlc.arg(gap), more=sqlc.arg(more)
WHERE stream=sqlc.arg(stream) AND generation=sqlc.arg(generation);

-- name: InsertAutomationEvent :one
INSERT INTO automation_events(stream,identity,payload) VALUES(?,?,?)
ON CONFLICT(stream,identity) DO NOTHING RETURNING seq;

-- name: SubscribeAutomationEvent :exec
INSERT INTO automation_checks(automation_id,revision,event_seq,baseline,checked_at)
SELECT a.id, a.revision, sqlc.arg(event_seq), b.baseline, sqlc.arg(now)
FROM automation_subscriptions b JOIN automations a ON a.id=b.automation_id
WHERE b.stream=sqlc.arg(stream) AND (b.start_after=0 OR b.start_after<CAST(sqlc.arg(source_sequence) AS INTEGER))
ORDER BY a.id;

-- name: FinishAutomationBaseline :exec
UPDATE automation_subscriptions SET baseline=FALSE
WHERE stream=? AND baseline;

-- name: PendingAutomationChecks :many
SELECT c.*, e.payload, a.enabled, a.revision AS current_revision, v.event_trigger,
    CAST((a.target='standalone' OR p.id IS NOT NULL AND p.archived_at IS NULL) AS INTEGER) AS available
FROM automation_checks c JOIN automations a ON a.id=c.automation_id
JOIN automation_versions v ON v.automation_id=c.automation_id AND v.revision=c.revision
JOIN automation_events e ON e.seq=c.event_seq LEFT JOIN projects p ON p.id=a.project_id
-- Leave a durable task obligation outstanding while its queue is full.
WHERE c.reason='' AND NOT (e.stream GLOB 'ao.task.completed@*' AND a.enabled AND a.revision=c.revision
    AND (a.target='standalone' OR p.id IS NOT NULL AND p.archived_at IS NULL)
    AND (SELECT COUNT(*) FROM automation_runs r WHERE r.automation_id=a.id AND r.status='pending' AND r.event_input<>'') >= CAST(sqlc.arg(queue_limit) AS INTEGER))
ORDER BY c.seq LIMIT sqlc.arg(batch_size);

-- name: QueueAutomationEvent :execrows
INSERT INTO automation_runs(id, automation_id, scheduled_for, status, created_at, updated_at,
    revision, standalone, worktree_project_id, event_input)
SELECT sqlc.arg(run_id), a.id, sqlc.arg(now), 'pending', sqlc.arg(now), sqlc.arg(now),
    a.revision, a.target='standalone', CASE WHEN a.target='worktree' THEN a.project_id ELSE '' END, sqlc.arg(event_input)
FROM automations a WHERE a.id=sqlc.arg(automation_id) AND a.enabled AND a.revision=sqlc.arg(revision)
    AND (SELECT COUNT(*) FROM automation_runs r WHERE r.automation_id=a.id AND r.status='pending' AND r.event_input<>'') < CAST(sqlc.arg(queue_limit) AS INTEGER);

-- name: DecideAutomationEvent :execrows
UPDATE automation_checks SET reason=?,run_id=?,checked_at=? WHERE seq=? AND reason='';

-- name: CheckpointAutomation :exec
UPDATE automation_subscriptions SET checkpoint=? WHERE automation_id=?;

-- name: ListAutomationChecks :many
SELECT c.*,e.identity,e.stream,e.payload FROM automation_checks c JOIN automation_events e ON e.seq=c.event_seq
WHERE c.automation_id=sqlc.arg(automation_id) AND c.seq < sqlc.arg(before_seq) AND c.reason<>''
ORDER BY c.seq DESC LIMIT sqlc.arg(page_limit);

-- name: AutomationRunHead :one
SELECT CAST(COALESCE(MAX(sequence),0) AS INTEGER) FROM automation_run_creations;

-- name: AutomationRunEvents :many
SELECT * FROM automation_run_creations
WHERE sequence>? ORDER BY sequence LIMIT ?;

-- name: AutomationSourceProjects :many
SELECT id FROM projects WHERE archived_at IS NULL ORDER BY id;

-- name: SubscribedAutomationStreams :many
SELECT DISTINCT stream FROM automation_subscriptions;

-- name: InheritAutomationOrigin :exec
-- Direct spawns have no coordination request. A tracked spawn may already
-- have inherited ancestry from the session insert trigger.
INSERT INTO automation_session_origins(session_id)
SELECT CAST(sqlc.arg(child) AS TEXT) FROM automation_session_origins o WHERE o.session_id=sqlc.arg(parent)
ON CONFLICT(session_id) DO NOTHING;
