-- name: UpsertReview :exec
INSERT INTO review (id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (session_id, harness, slot) DO UPDATE SET
    project_id = excluded.project_id,
    agent_config_json = excluded.agent_config_json,
    pr_url = excluded.pr_url,
    reviewer_handle_id = excluded.reviewer_handle_id,
    agent_session_id = CASE WHEN excluded.agent_session_id != '' THEN excluded.agent_session_id ELSE review.agent_session_id END,
    reviewer_activity_state = CASE WHEN excluded.reviewer_activity_state != '' THEN excluded.reviewer_activity_state ELSE review.reviewer_activity_state END,
    reviewer_launch_id = CASE WHEN excluded.reviewer_launch_id != '' THEN excluded.reviewer_launch_id ELSE review.reviewer_launch_id END,
	interface_mode = excluded.interface_mode,
	provider_conversation_id = CASE WHEN excluded.provider_conversation_id != '' THEN excluded.provider_conversation_id ELSE review.provider_conversation_id END,
	controller_generation = CASE WHEN excluded.controller_generation != '' THEN excluded.controller_generation ELSE review.controller_generation END,
	controller_error = excluded.controller_error,
    is_archived = excluded.is_archived,
    updated_at = excluded.updated_at;

-- name: GetReviewBySession :one
SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at
FROM review WHERE session_id = ? AND slot = '' ORDER BY updated_at DESC, created_at DESC, id DESC LIMIT 1;

-- name: GetReviewBySessionAndHarness :one
SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at
FROM review WHERE session_id = ? AND harness = ? AND slot = '';

-- name: GetReviewByID :one
SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at
FROM review WHERE id = ?;

-- name: ListReviewsBySession :many
SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at
FROM review WHERE session_id = ? ORDER BY updated_at DESC, created_at DESC, id DESC;

-- name: ListLiveReviewerHandles :many
-- Every review row that currently owns a live TUI reviewer pane, across the
-- whole daemon: reviewer processes have no session row of their own (their
-- identity is this table's reviewer_handle_id), and a reviewer outlives the
-- worker that spawned it, so this is the only way to find one that survived
-- its worker's death.
SELECT id, session_id, harness, reviewer_handle_id
FROM review WHERE reviewer_handle_id != '';

-- name: SetReviewInterfaceMode :execrows
UPDATE review SET interface_mode = ?, reviewer_handle_id = CASE WHEN ? = 'chat' THEN '' ELSE reviewer_handle_id END,
    provider_conversation_id = CASE WHEN ? = 'tui' THEN '' ELSE provider_conversation_id END,
    controller_generation = CASE WHEN ? = 'chat' THEN '' ELSE controller_generation END,
    controller_error = '', updated_at = ? WHERE id = ?;

-- name: RestoreReviewLaunchState :execrows
UPDATE review SET pr_url = ?, interface_mode = ?, reviewer_handle_id = ?, agent_session_id = ?,
    reviewer_activity_state = ?, reviewer_launch_id = ?, provider_conversation_id = ?,
    controller_generation = ?, controller_error = ?, is_archived = ?, updated_at = ? WHERE id = ?;

-- name: ClaimReviewChatController :execrows
UPDATE review SET provider_conversation_id = ?, controller_generation = ?, controller_error = '', updated_at = ?
WHERE id = ? AND interface_mode = 'chat' AND is_archived = FALSE;

-- name: RecordReviewChatControllerError :execrows
UPDATE review SET controller_error = ?, updated_at = ? WHERE id = ? AND interface_mode = 'chat' AND is_archived = FALSE;

-- name: ListRecoverableChatReviews :many
SELECT id, session_id, project_id, harness, pr_url, reviewer_handle_id, agent_session_id, reviewer_activity_state, reviewer_launch_id, interface_mode, provider_conversation_id, controller_generation, controller_error, is_archived, slot, agent_config_json, created_at, updated_at
FROM review WHERE interface_mode = 'chat' AND is_archived = FALSE AND provider_conversation_id != '' ORDER BY updated_at, id;

-- name: UpdateReviewAgentSessionID :execrows
UPDATE review SET agent_session_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;

-- name: UpdateReviewActivity :execrows
UPDATE review SET
    agent_session_id = CASE WHEN ? != '' THEN ? ELSE agent_session_id END,
    reviewer_activity_state = CASE WHEN ? != '' THEN ? ELSE reviewer_activity_state END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = ? AND NOT is_archived
  AND NOT (reviewer_activity_state = 'exited' AND reviewer_handle_id = '' AND controller_generation = '')
  AND ((? != '' AND reviewer_launch_id = ?)
    OR (? = '' AND reviewer_launch_id = ''));

-- name: InsertReviewRun :exec
INSERT INTO review_run (id, review_id, session_id, batch_id, harness, trigger_source, pr_url, target_sha, status, verdict, body, github_review_id, created_at, auto_inject_review, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateReviewRunResult :execrows
UPDATE review_run SET status = ?, verdict = ?, body = ?, github_review_id = ?, auto_inject_review = ? WHERE id = ? AND status = 'running';

-- name: SupersedeStaleRunningReviewRuns :execrows
UPDATE review_run SET status = 'failed', body = ? WHERE session_id = ? AND pr_url = ? AND target_sha != ? AND status = 'running' AND verdict = '';

-- name: CancelRunningReviewRunsBySession :execrows
UPDATE review_run SET status = 'cancelled', body = ? WHERE session_id = ? AND status = 'running' AND verdict = '';

-- name: CancelRunningReviewRunsBySessionAndHarness :execrows
UPDATE review_run SET status = 'cancelled', body = ? WHERE session_id = ? AND harness = ? AND status = 'running' AND verdict = '';

-- name: GetReviewRun :one
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE id = ?;

-- name: GetReviewRunBySessionPRAndSHA :one
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE parent_run_id = '' AND session_id = ? AND pr_url = ? AND target_sha = ? ORDER BY created_at DESC LIMIT 1;

-- name: GetReviewRunBySessionPRSHAAndHarness :one
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE parent_run_id = '' AND session_id = ? AND pr_url = ? AND target_sha = ? AND harness = ? ORDER BY created_at DESC LIMIT 1;

-- name: ListReviewRunsBySession :many
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE session_id = ? ORDER BY created_at DESC;

-- name: ListRunningReviewRunsBySession :many
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE session_id = ? AND status = 'running' AND verdict = '' ORDER BY created_at DESC;

-- name: ListReviewRunsByBatch :many
SELECT id, review_id, session_id, harness, pr_url, target_sha, status, verdict, body, created_at, github_review_id, delivered_at, batch_id, auto_inject_review, trigger_source, parent_run_id, panel_snapshot, panel_dispatched, workflow_base_sha
FROM review_run WHERE session_id = ? AND batch_id = ? ORDER BY created_at ASC, id ASC;

-- name: ListCurrentHeadReviewRunsBySession :many
-- AO review passes recorded against each PR's CURRENT head commit. Passes for
-- an earlier head are excluded here so a stale run can never decide the
-- session's Kanban column. The latest same-head pass per (pr, harness) wins,
-- so a superseded retry cannot outvote the rerun that replaced it.
-- failed_auto_runs matches the planner's retry budget for this harness on
-- this head, including unlabelled passes. auto_retry_blocked mirrors the other
-- reasons auto review will not run this head again for this harness: any
-- cancelled pass, or any pass with a verdict, even if a later pass superseded it.
SELECT review_run.id, review_run.harness, review_run.pr_url, review_run.target_sha, review_run.workflow_base_sha, review_run.status, review_run.verdict, review_run.created_at,
       (
           SELECT COUNT(*)
           FROM review_run failed
           WHERE failed.parent_run_id = '' AND failed.session_id = review_run.session_id
             AND failed.pr_url = review_run.pr_url
             AND failed.target_sha = review_run.target_sha
             AND (failed.workflow_base_sha = '' OR failed.workflow_base_sha = pr.base_sha)
             AND failed.harness IN (review_run.harness, '')
             AND failed.status = 'failed'
             AND failed.trigger_source = 'auto'
       ) AS failed_auto_runs,
       CAST(EXISTS (
           SELECT 1
           FROM review_run settled
           WHERE settled.parent_run_id = '' AND settled.session_id = review_run.session_id
             AND settled.pr_url = review_run.pr_url
             AND settled.target_sha = review_run.target_sha
             AND (settled.workflow_base_sha = '' OR settled.workflow_base_sha = pr.base_sha)
             AND settled.harness = review_run.harness
             AND (settled.status = 'cancelled' OR settled.verdict IN ('approved', 'changes_requested'))
       ) AS INTEGER) AS auto_retry_blocked
FROM review_run
JOIN pr ON pr.url = review_run.pr_url
WHERE review_run.parent_run_id = '' AND review_run.session_id = ?
  AND pr.head_sha != ''
  AND review_run.target_sha = pr.head_sha
  AND (review_run.workflow_base_sha = '' OR review_run.workflow_base_sha = pr.base_sha)
  AND NOT EXISTS (
      SELECT 1
      FROM review_run newer
      WHERE newer.parent_run_id = '' AND newer.session_id = review_run.session_id
        AND newer.pr_url = review_run.pr_url
        AND newer.target_sha = review_run.target_sha
             AND (newer.workflow_base_sha = '' OR newer.workflow_base_sha = pr.base_sha)
        AND newer.harness = review_run.harness
        AND (
            newer.created_at > review_run.created_at
            OR (newer.created_at = review_run.created_at AND newer.id > review_run.id)
        )
  );

-- name: ListCurrentHeadReviewRunsBySessions :many
-- Batch form of ListCurrentHeadReviewRunsBySession for session-list reads.
-- The latest same-head pass per (session, pr, harness) wins, so the board does
-- not read a superseded retry beside the run that replaced it.
WITH wanted_session AS (
    SELECT CAST(j.value AS TEXT) AS session_id
    FROM json_each(?) AS j
)
SELECT review_run.session_id, review_run.id, review_run.harness, review_run.pr_url, review_run.target_sha, review_run.workflow_base_sha, review_run.status, review_run.verdict, review_run.created_at,
       (
           SELECT COUNT(*)
           FROM review_run failed
           WHERE failed.parent_run_id = '' AND failed.session_id = review_run.session_id
             AND failed.pr_url = review_run.pr_url
             AND failed.target_sha = review_run.target_sha
             AND (failed.workflow_base_sha = '' OR failed.workflow_base_sha = pr.base_sha)
             AND failed.harness IN (review_run.harness, '')
             AND failed.status = 'failed'
             AND failed.trigger_source = 'auto'
       ) AS failed_auto_runs,
       CAST(EXISTS (
           SELECT 1
           FROM review_run settled
           WHERE settled.parent_run_id = '' AND settled.session_id = review_run.session_id
             AND settled.pr_url = review_run.pr_url
             AND settled.target_sha = review_run.target_sha
             AND (settled.workflow_base_sha = '' OR settled.workflow_base_sha = pr.base_sha)
             AND settled.harness = review_run.harness
             AND (settled.status = 'cancelled' OR settled.verdict IN ('approved', 'changes_requested'))
       ) AS INTEGER) AS auto_retry_blocked
FROM review_run
JOIN pr ON pr.url = review_run.pr_url
JOIN wanted_session ON wanted_session.session_id = review_run.session_id
WHERE review_run.parent_run_id = '' AND pr.head_sha != ''
  AND review_run.target_sha = pr.head_sha
  AND (review_run.workflow_base_sha = '' OR review_run.workflow_base_sha = pr.base_sha)
  AND NOT EXISTS (
      SELECT 1
      FROM review_run newer
      WHERE newer.parent_run_id = '' AND newer.session_id = review_run.session_id
        AND newer.pr_url = review_run.pr_url
        AND newer.target_sha = review_run.target_sha
             AND (newer.workflow_base_sha = '' OR newer.workflow_base_sha = pr.base_sha)
        AND newer.harness = review_run.harness
        AND (
            newer.created_at > review_run.created_at
            OR (newer.created_at = review_run.created_at AND newer.id > review_run.id)
        )
  );

-- name: FailUnsubmittedReviewBatchForChatTurn :exec
UPDATE review_run SET status = 'failed', body = 'reviewer Chat turn ended without submitting a result'
WHERE status = 'running' AND verdict = '' AND batch_id != ''
  AND EXISTS (
    SELECT 1 FROM conversation_turns AS turn
    JOIN conversation_messages AS message ON message.turn_id = turn.id AND message.conversation_id = turn.conversation_id
    JOIN review ON review.id = turn.handled_by_review_id
    WHERE turn.id = sqlc.arg(turn_id)
      AND turn.state IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
      AND turn.handled_by_review_id = review_run.review_id
      AND turn.controller_generation != '' AND turn.controller_generation = review.controller_generation
      AND review.interface_mode = 'chat'
      AND message.role = 'user' AND message.origin = 'daemon'
      AND message.client_message_id = 'review-batch:' || review_run.batch_id
  );

-- name: ArchiveReviewsBySession :exec
UPDATE review SET is_archived = TRUE, reviewer_handle_id = '', reviewer_launch_id = '',
    controller_generation = '', reviewer_activity_state = 'exited', updated_at = ? WHERE session_id = ?;

-- name: SetReviewPanelSnapshot :execrows
UPDATE review_run SET panel_snapshot = ? WHERE id = ? AND status = 'running' AND parent_run_id = '';

-- name: ClaimReviewPanel :execrows
UPDATE review_run SET panel_dispatched = TRUE WHERE batch_id = (SELECT root.batch_id FROM review_run AS root WHERE root.id = ?) AND parent_run_id = '' AND status = 'running' AND panel_dispatched = FALSE AND panel_snapshot != '';

-- name: ListActiveReviewPanels :many
SELECT main_run.* FROM review_run AS main_run
WHERE main_run.parent_run_id = '' AND main_run.panel_snapshot != ''
 AND (main_run.status = 'running' OR EXISTS (
  SELECT 1 FROM review_run report JOIN review member ON member.id = report.review_id
  WHERE report.parent_run_id = main_run.id AND member.is_archived = FALSE
 ))
ORDER BY CASE main_run.status WHEN 'running' THEN 0 ELSE 1 END, main_run.created_at, main_run.id;

-- name: ReviewPanelDispatchExists :one
SELECT EXISTS (
 SELECT 1 FROM conversations conversation
 JOIN conversation_messages message ON message.conversation_id = conversation.id
 WHERE conversation.current_review_id = ? AND message.client_message_id = ?
 AND message.role = 'user' AND message.origin = 'daemon'
);

-- name: RecordReviewPanelDispatch :exec
UPDATE review_run SET panel_snapshot = ? WHERE batch_id = ? AND parent_run_id = '' AND status = 'running' AND panel_dispatched = TRUE;

-- name: GetTaskReviewerSettings :one
SELECT settings_json FROM task_reviewer_settings WHERE session_id = ?;

-- name: SaveTaskReviewerSettings :exec
INSERT INTO task_reviewer_settings(session_id, settings_json) VALUES (?, ?)
ON CONFLICT(session_id) DO UPDATE SET settings_json = excluded.settings_json;

-- name: SkipWaitingPanelReports :exec
UPDATE review_run SET status = 'cancelled', verdict = '', body = 'Skipped by user; this supporting reviewer is no longer required.'
WHERE review_run.review_id = ? AND review_run.parent_run_id != ''
 AND review_run.status IN ('running', 'failed', 'cancelled')
 AND EXISTS (SELECT 1 FROM review_run parent WHERE parent.id = review_run.parent_run_id
   AND parent.status = 'running' AND parent.panel_dispatched = FALSE);

-- name: UseSessionPrimaryReviewerSettings :exec
UPDATE task_reviewer_settings
SET settings_json = json_set(settings_json, '$.primaryFromSession', json('true'))
WHERE session_id = ?;

-- name: SetReviewLaunchConfig :execrows
UPDATE review SET agent_config_json = ?, updated_at = ?
WHERE id = ? AND reviewer_launch_id = ?;

-- name: ReleaseReviewer :exec
-- Ownership was compared inside the writer transaction. Preserve the saved
-- conversation and the launch fence for ordinary stops. Do not touch timestamps
-- or emit change events for reviewers already released.
UPDATE review SET reviewer_handle_id = '', controller_generation = '',
    reviewer_activity_state = 'exited', is_archived = sqlc.arg(archive),
    reviewer_launch_id = CASE WHEN sqlc.arg(archive) THEN '' ELSE reviewer_launch_id END,
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND (reviewer_handle_id <> '' OR controller_generation <> ''
    OR reviewer_activity_state <> 'exited' OR is_archived <> sqlc.arg(archive));

-- name: ListStoppedTaskReviewers :many
-- A lifecycle receipt must cover the current worker generation and workflow
-- epoch. review.updated_at may have been rewritten by a later host-wide stop.
SELECT r.id, r.session_id, r.project_id, r.harness, r.pr_url, r.reviewer_handle_id,
    r.agent_session_id, r.reviewer_activity_state, r.reviewer_launch_id, r.interface_mode,
    r.provider_conversation_id, r.controller_generation, r.controller_error,
    r.is_archived, r.slot, r.agent_config_json, r.created_at, r.updated_at
FROM review r JOIN sessions s ON s.id = r.session_id
JOIN task_workflows t ON t.task_id = s.id
WHERE (r.id = sqlc.arg(candidate) OR sqlc.arg(candidate) = '')
  AND NOT r.is_archived AND r.reviewer_handle_id = ''
  AND (r.reviewer_activity_state <> 'exited' OR r.controller_generation <> '')
  AND s.activity_state = 'exited' AND NOT s.task_agent_stop_pending
  AND (s.is_terminated OR t.lifecycle = 'archived')
  AND EXISTS (
    SELECT 1 FROM task_operations o JOIN task_operation_members m ON m.operation_id = o.id
    WHERE o.task_id = t.task_id AND o.epoch = t.epoch AND o.phase = 'succeeded'
      AND o.command IN ('stop_and_archive', 'complete', 'hold')
      AND m.session_id = s.id AND m.stopped AND m.runtime_launch_id = s.runtime_launch_id
      AND m.controller_generation = s.controller_generation
      AND r.created_at <= o.updated_at
      AND NOT EXISTS (SELECT 1 FROM review_run rr WHERE rr.review_id = r.id
          AND rr.created_at > o.updated_at))
  AND NOT EXISTS (SELECT 1 FROM task_operations a WHERE a.task_id = s.id
                  AND a.phase NOT IN ('succeeded','failed','cancelled'))
  AND NOT EXISTS (SELECT 1 FROM review_chat_retirements j WHERE j.review_id = r.id
                  AND j.controller_generation = r.controller_generation AND j.state <> 'confirmed')
  AND NOT EXISTS (SELECT 1 FROM review_run rr WHERE rr.review_id = r.id AND rr.status = 'running');

-- name: CancelStoppedReviewRun :exec
UPDATE review_run SET status = 'cancelled', body = ?
WHERE id = ? AND review_id = ? AND status = 'running' AND verdict = '';
