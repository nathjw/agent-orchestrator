-- name: CreateNotification :one
INSERT INTO notifications (
    id, session_id, project_id, pr_url, type, title, body, status, created_at, source_key
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetNotificationBySourceKey :one
SELECT * FROM notifications WHERE source_key = ? LIMIT 1;

-- The result's saved policy is independent of the session's current switch.
-- Provider feedback first observed with injection disabled remains manual too.
-- name: GetNotificationReviewAutoInject :one
SELECT CAST(CASE
    WHEN r.auto_inject_review = FALSE THEN FALSE
    WHEN EXISTS (
        SELECT 1 FROM pr_reviews p
        WHERE r.github_review_id != '' AND p.pr_url = r.pr_url AND p.review_id = r.github_review_id
          AND p.auto_inject_review = FALSE
    ) THEN FALSE
    WHEN EXISTS (
        SELECT 1 FROM pr_comment c
        WHERE r.github_review_id != '' AND c.pr_url = r.pr_url AND c.review_id = r.github_review_id
          AND c.auto_inject_review = FALSE
    ) THEN FALSE
    ELSE TRUE
END AS INTEGER) AS eligible
FROM notifications n
JOIN review_run r ON r.id = substr(n.source_key, length('review_run:') + 1)
    AND n.session_id = r.session_id AND n.pr_url = r.pr_url
WHERE n.id = ? AND n.type = 'review_changes_requested'
    AND n.source_key = 'review_run:' || r.id
    AND r.status IN ('complete', 'delivered') AND r.verdict = 'changes_requested'
    AND r.parent_run_id = ''
    AND (r.auto_inject_review = FALSE OR r.github_review_id != '' OR r.status = 'delivered');

-- name: ListUnreadNotificationsPage :many
SELECT *
FROM notifications
WHERE status = 'unread'
  AND dismissed_at IS NULL
  AND (
    CAST(sqlc.arg(before_id) AS TEXT) = ''
    OR created_at < sqlc.arg(before_created_at)
    OR (created_at = sqlc.arg(before_created_at) AND id < CAST(sqlc.arg(before_id) AS TEXT))
  )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_limit);

-- Unresolved is the still-actionable set: the underlying issue has not gone
-- away yet. Terminal facts (pr_merged, pr_closed_unmerged) describe something
-- that already happened, so they are unseen-only and never listed here.
-- name: ListUnresolvedNotificationsPage :many
SELECT *
FROM notifications
WHERE resolved_at IS NULL
  AND dismissed_at IS NULL
  AND type IN ('needs_input', 'ready_to_merge')
  AND (
    CAST(sqlc.arg(before_id) AS TEXT) = ''
    OR created_at < sqlc.arg(before_created_at)
    OR (created_at = sqlc.arg(before_created_at) AND id < CAST(sqlc.arg(before_id) AS TEXT))
  )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_limit);

-- name: ListNotificationsPage :many
SELECT *
FROM notifications
WHERE dismissed_at IS NULL
  AND (
    CAST(sqlc.arg(before_id) AS TEXT) = ''
    OR created_at < sqlc.arg(before_created_at)
    OR (created_at = sqlc.arg(before_created_at) AND id < CAST(sqlc.arg(before_id) AS TEXT))
  )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_limit);

-- name: CountUnreadNotifications :one
SELECT COUNT(*)
FROM notifications
WHERE status = 'unread'
  AND dismissed_at IS NULL;

-- name: CountUnresolvedNotifications :one
SELECT COUNT(*)
FROM notifications
WHERE resolved_at IS NULL
  AND dismissed_at IS NULL
  AND type IN ('needs_input', 'ready_to_merge');

-- name: MarkNotificationRead :one
UPDATE notifications
SET status = 'read'
WHERE id = ?
  AND status = 'unread'
  AND dismissed_at IS NULL
RETURNING *;

-- name: MarkAllNotificationsRead :execrows
UPDATE notifications
SET status = 'read'
WHERE status = 'unread'
  AND dismissed_at IS NULL;

-- name: ResolveSessionNotificationsByType :many
UPDATE notifications
SET resolved_at = sqlc.arg(resolved_at)
WHERE session_id = sqlc.arg(session_id)
  AND type = sqlc.arg(type)
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NULL
RETURNING *;

-- Dismissed rows are dedupe tombstones, not visible history. Once the issue
-- resolves they have no remaining purpose and must not emit resolved events.
-- name: DeleteDismissedSessionNotificationsByType :execrows
DELETE FROM notifications
WHERE session_id = sqlc.arg(session_id)
  AND type = sqlc.arg(type)
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NOT NULL;

-- name: ResolvePRNotificationsByType :many
UPDATE notifications
SET resolved_at = sqlc.arg(resolved_at)
WHERE pr_url = sqlc.arg(pr_url)
  AND type = sqlc.arg(type)
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NULL
RETURNING *;

-- name: DeleteDismissedPRNotificationsByType :execrows
DELETE FROM notifications
WHERE pr_url = sqlc.arg(pr_url)
  AND type = sqlc.arg(type)
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NOT NULL;

-- Readiness is more than open/closed: draft, CI, review decision, unresolved
-- human comments, and mergeability all block a merge. Rather than restate that
-- rule in SQL and let it drift from the live path, this returns the open rows
-- and lets domain.MergeReadiness judge them against the stored PR facts.
-- name: ListOpenReadyToMergeNotifications :many
SELECT *
FROM notifications
WHERE type = 'ready_to_merge'
  AND resolved_at IS NULL;

-- Restart reconciliation: a resolution transition observed while the daemon was
-- down never reaches lifecycle, so open rows are re-checked against the durable
-- session/PR facts on startup.
-- name: ResolveStaleNeedsInputNotifications :many
UPDATE notifications
SET resolved_at = sqlc.arg(resolved_at)
WHERE type = 'needs_input'
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NULL
  AND session_id IN (
    SELECT id FROM sessions
    WHERE is_terminated = TRUE
       OR activity_state NOT IN ('waiting_input', 'blocked')
  )
RETURNING *;

-- name: DeleteStaleDismissedNeedsInputNotifications :execrows
DELETE FROM notifications
WHERE type = 'needs_input'
  AND source_key NOT LIKE 'group-cost:%'
  AND (source_key NOT LIKE 'task-cost:%' OR NOT EXISTS (SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1))
  AND resolved_at IS NULL
  AND dismissed_at IS NOT NULL
  AND session_id IN (
    SELECT id FROM sessions
    WHERE is_terminated = TRUE
       OR activity_state NOT IN ('waiting_input', 'blocked')
  );

-- name: GetOpenNotificationByDedupe :one
SELECT *
FROM notifications
WHERE session_id = ?
  AND type = ?
  AND pr_url = ?
  AND (status = 'unread' OR resolved_at IS NULL)
LIMIT 1;

-- name: ClearAllNotifications :execrows
UPDATE notifications
SET dismissed_at = CURRENT_TIMESTAMP,
    status = 'read'
WHERE dismissed_at IS NULL;

-- Resolved notifications no longer carry a live dedupe fact. Remove them in
-- the same transaction that dismisses visible history so only open tombstones
-- remain.
-- name: DeleteResolvedDismissedNotifications :execrows
DELETE FROM notifications
WHERE dismissed_at IS NOT NULL
  AND resolved_at IS NOT NULL;

-- Read before dismissal so the delete response and live event keep the row's
-- original unread state. Clients use that state to decrement their badge.
-- name: GetNotificationForDismissal :one
SELECT *
FROM notifications
WHERE id = ?
  AND dismissed_at IS NULL;

-- name: DismissNotification :execrows
UPDATE notifications
SET dismissed_at = CURRENT_TIMESTAMP,
    status = 'read'
WHERE id = ?
  AND dismissed_at IS NULL;

-- A correction can commit before the last stop, or a new breach can
-- supersede the old one before publication. Match the exact active breach.
-- name: ResolveReleasedGroupNotices :many
UPDATE notifications SET resolved_at=?
WHERE resolved_at IS NULL AND type='needs_input' AND source_key LIKE 'group-cost:%'
AND NOT EXISTS (SELECT 1 FROM task_groups g WHERE g.cost_held
 AND notifications.source_key='group-cost:'||g.breach_id)
RETURNING *;

-- name: ResolveTaskBudgetNotices :many
UPDATE notifications SET resolved_at=sqlc.arg(resolved_at)
WHERE session_id=sqlc.arg(session_id) AND source_key LIKE 'task-cost:%' AND resolved_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM task_cost_limits b WHERE b.task_id=notifications.session_id AND b.reached=1)
RETURNING *;
