-- name: GetAutomationSource :one
SELECT * FROM automation_sources WHERE stream=?;

-- name: ActiveAutomationSource :one
SELECT s.* FROM automation_sources s WHERE s.stream=? AND EXISTS (
    SELECT 1 FROM automation_subscriptions b WHERE b.stream=s.stream
) AND NOT EXISTS (
    SELECT 1 FROM automation_checks c JOIN automation_events e ON e.seq=c.event_seq
    WHERE c.reason='' AND e.release_at='' AND e.stream=s.stream
);

-- name: AdvanceAutomationSource :execrows
UPDATE automation_sources SET generation=generation+1, checked_at=sqlc.arg(now),
    next_poll_at=sqlc.narg(next_poll_at), resync_required=sqlc.arg(resync_required),
    failures=CASE WHEN sqlc.arg(failure)='' THEN 0 ELSE failures+1 END,
    failure=sqlc.arg(failure), cursor=sqlc.arg(cursor),
    succeeded_at=CASE WHEN sqlc.arg(failure)='' THEN sqlc.arg(now) ELSE succeeded_at END,
    gaps=gaps+sqlc.arg(gap), more=sqlc.arg(more)
WHERE stream=sqlc.arg(stream) AND generation=sqlc.arg(generation);

-- name: InsertAutomationEvent :one
INSERT INTO automation_events(stream,identity,payload,release_at,branch_digest) VALUES(?,?,?,?,?)
ON CONFLICT(stream,identity) DO NOTHING RETURNING seq;

-- name: ReleaseAutomationEvents :many
UPDATE automation_events SET release_at=''
WHERE stream=sqlc.arg(stream) AND release_at<>'' AND release_at<=sqlc.arg(through)
RETURNING seq;

-- name: SubscribeAutomationEvent :exec
INSERT INTO automation_checks(automation_id,revision,event_seq,baseline,checked_at)
SELECT a.id, a.revision, sqlc.arg(event_seq), b.baseline, sqlc.arg(now)
FROM automation_subscriptions b JOIN automations a ON a.id=b.automation_id
WHERE b.stream=sqlc.arg(stream) AND (b.start_after=0 OR b.start_after<CAST(sqlc.arg(source_sequence) AS INTEGER))
ORDER BY a.id
-- On release refresh baseline coverage, preserving the observed revision.
ON CONFLICT(automation_id,event_seq) DO UPDATE SET baseline=excluded.baseline
WHERE automation_checks.reason='';

-- name: StartAutomationBaseline :exec
UPDATE automation_subscriptions SET baseline_started=TRUE WHERE stream=? AND baseline;

-- name: FinishAutomationBaseline :exec
UPDATE automation_subscriptions SET baseline=FALSE, baseline_started=FALSE
WHERE stream=sqlc.arg(stream) AND baseline
AND (baseline_started OR CAST(sqlc.arg(include_joiners) AS INTEGER)=1);

-- name: ProviderCooldown :one
SELECT until_ms FROM provider_cooldowns WHERE host=?;

-- name: ExtendProviderCooldown :exec
INSERT INTO provider_cooldowns(host,until_ms) VALUES(?,?)
ON CONFLICT(host) DO UPDATE SET until_ms=excluded.until_ms
WHERE excluded.until_ms>provider_cooldowns.until_ms;

-- name: RetireUnsubscribedAutomationEvents :exec
-- No future poll will advance these cutoffs. Include events whose checks
-- disappeared with a deleted automation.
UPDATE automation_events SET release_at=''
WHERE release_at<>'' AND NOT EXISTS (
    SELECT 1 FROM automation_subscriptions b WHERE b.stream=automation_events.stream
);

-- name: PendingAutomationChecks :many
SELECT c.*, e.payload, e.branch_digest, a.enabled, a.revision AS current_revision, v.event_trigger,
    CAST(b.automation_id IS NOT NULL AS INTEGER) AS subscribed,
    CAST((a.target='standalone' OR p.id IS NOT NULL AND p.archived_at IS NULL) AS INTEGER) AS available
FROM automation_checks c JOIN automations a ON a.id=c.automation_id
JOIN automation_versions v ON v.automation_id=c.automation_id AND v.revision=c.revision
JOIN automation_events e ON e.seq=c.event_seq LEFT JOIN projects p ON p.id=a.project_id
LEFT JOIN automation_subscriptions b ON b.automation_id=c.automation_id AND b.stream=e.stream
-- Leave a durable task obligation outstanding while its queue is full.
WHERE c.reason='' AND e.release_at='' AND NOT ((e.stream GLOB 'ao.task.completed@*' OR e.stream GLOB 'ao.pr.merged@*') AND a.enabled AND a.revision=c.revision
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
-- A deferred check can finish after a later sequence.
UPDATE automation_subscriptions SET checkpoint=sqlc.arg(checkpoint)
WHERE automation_id=sqlc.arg(automation_id) AND checkpoint<sqlc.arg(checkpoint);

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
SELECT s.stream FROM automation_sources s
WHERE EXISTS (SELECT 1 FROM automation_subscriptions b WHERE b.stream=s.stream)
-- Rotate ties within one scheduler tick toward resources that still need
-- their first successful read or last succeeded furthest in the past.
AND (NOT s.resync_required OR CAST(sqlc.arg(include_gaps) AS INTEGER)=1) ORDER BY s.checked_at,s.succeeded_at,s.stream;

-- name: ResyncAutomationSource :execrows
UPDATE automation_sources SET cursor='',generation=generation+1,more=FALSE,
    failure='', failures=0, next_poll_at=NULL, resync_required=FALSE
WHERE stream=? AND gaps=? AND resync_required;

-- name: RestartAutomationBaseline :exec
UPDATE automation_subscriptions SET baseline=TRUE, baseline_started=FALSE WHERE stream=?;

-- name: AutomationHistoryBoundary :one
-- Only evict events outside the reader's replay window. Protect obligations
-- regardless of how far a subscriber is behind.
SELECT e.seq, CAST(COALESCE(MAX(json_extract(old.payload,'$.occurredAt')),'') AS TEXT) AS latest
FROM (SELECT h.seq FROM automation_events h WHERE h.stream=sqlc.arg(stream)
      ORDER BY h.seq DESC LIMIT 1 OFFSET sqlc.arg(retain)) e
JOIN automation_events old ON old.stream=sqlc.arg(stream) AND old.seq<=e.seq
GROUP BY e.seq;

-- name: TrimAutomationChecks :exec
DELETE FROM automation_checks WHERE reason<>'' AND event_seq IN
    (SELECT h.seq FROM automation_events h WHERE h.stream=? AND h.seq<=?);

-- name: TrimAutomationHistory :exec
DELETE FROM automation_events WHERE stream=? AND automation_events.seq<=? AND release_at=''
AND NOT EXISTS (SELECT 1 FROM automation_checks WHERE event_seq=automation_events.seq);

-- name: ExpireAutomationHistory :exec
UPDATE automation_sources SET resync_required=TRUE, gaps=gaps+1, next_poll_at=NULL,
    failure='history_expired' WHERE stream=?;

-- name: InheritAutomationOrigin :exec
-- Direct spawns have no coordination request. A tracked spawn may already
-- have inherited ancestry from the session insert trigger.
INSERT INTO automation_session_origins(session_id)
SELECT CAST(sqlc.arg(child) AS TEXT) FROM automation_session_origins o WHERE o.session_id=sqlc.arg(parent)
ON CONFLICT(session_id) DO NOTHING;
