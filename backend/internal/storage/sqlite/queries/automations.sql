-- name: InsertAutomation :exec
INSERT INTO automations (
    id, project_id, display_name, prompt, kind, harness, rrule_text,
    timezone, enabled, next_run_at, last_run_at, created_at, updated_at, model, mode, effort, template_id, use_case, account_id, target, approval_mode, use_memories, memory_scope, event_trigger, checkpoint_name, continue_conversation, compact_after_success, draft_grant
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetAutomation :one
SELECT * FROM automations
WHERE id = ?;

-- name: ListAutomations :many
SELECT * FROM automations
WHERE (sqlc.arg(archived) AND archived_at IS NOT NULL OR NOT sqlc.arg(archived) AND archived_at IS NULL)
  AND (sqlc.narg(project_id) IS NULL OR project_id = sqlc.narg(project_id))
  AND (sqlc.arg(enabled_filter) < 0 OR enabled = sqlc.arg(enabled_filter))
ORDER BY created_at, id
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: CountAutomations :one
SELECT COUNT(*)
FROM automations
WHERE (sqlc.arg(archived) AND archived_at IS NOT NULL OR NOT sqlc.arg(archived) AND archived_at IS NULL)
  AND (sqlc.narg(project_id) IS NULL OR project_id = sqlc.narg(project_id))
  AND (sqlc.arg(enabled_filter) < 0 OR enabled = sqlc.arg(enabled_filter));

-- name: UpdateAutomation :one
UPDATE automations
SET draft_grant=sqlc.arg(draft_grant), compact_after_success=sqlc.arg(compact_after_success), continue_conversation=sqlc.arg(continue_conversation),
    checkpoint_conversation=CASE WHEN sqlc.arg(continue_conversation)
        AND target=sqlc.arg(target) AND project_id IS sqlc.narg(project_id) THEN checkpoint_conversation ELSE '' END,
    event_trigger=sqlc.arg(event_trigger), checkpoint_name=sqlc.arg(checkpoint_name),
    checkpoint_files=CASE WHEN checkpoint_name<>sqlc.arg(checkpoint_name)
        OR target<>sqlc.arg(target) OR project_id IS NOT sqlc.narg(project_id) THEN '[]' ELSE checkpoint_files END,
    checkpoint_generation=checkpoint_generation+sqlc.arg(fence_checkpoint),
    checkpoint_since=CASE WHEN sqlc.arg(fence_checkpoint)=1 THEN revision+1 ELSE checkpoint_since END,
    target=sqlc.arg(target), project_id=sqlc.narg(project_id),
    approval_mode=sqlc.arg(approval_mode), use_memories=sqlc.arg(use_memories), memory_scope=sqlc.arg(memory_scope),
    account_id = sqlc.arg(account_id), display_name = sqlc.arg(display_name), prompt = sqlc.arg(prompt),
    kind = sqlc.arg(kind), harness = sqlc.arg(harness), model = sqlc.arg(model),
    mode = sqlc.arg(mode), effort = sqlc.arg(effort), rrule_text = sqlc.arg(rrule_text),
    timezone = sqlc.arg(timezone), enabled = sqlc.arg(enabled), updated_at = sqlc.arg(updated_at), use_case = sqlc.arg(use_case), revision = revision + 1,
    next_run_at = COALESCE(sqlc.narg(new_next), next_run_at)
WHERE automations.id = sqlc.arg(id) AND automations.revision = sqlc.arg(revision) AND archived_at IS NULL
  AND checkpoint_generation=sqlc.arg(checkpoint_generation)
  AND (automations.enabled OR NOT sqlc.arg(enabled) OR NOT EXISTS (
      SELECT 1 FROM automation_runs r WHERE r.automation_id=automations.id AND r.held))
  AND (next_run_at = sqlc.narg(expected_next) OR sqlc.narg(expected_next) IS NULL)
RETURNING *;

-- name: ListAutomationVersions :many
SELECT * FROM automation_versions
WHERE automation_id = sqlc.arg(automation_id) AND (revision < sqlc.arg(before_revision) OR sqlc.arg(before_revision) = 0)
ORDER BY revision DESC LIMIT sqlc.arg(page_limit);

-- name: GetAutomationDispatch :one
-- Legacy pending claims use the configuration captured at upgrade. Their
-- history stays unversioned even after they run.
SELECT v.* FROM automation_runs r
JOIN automations a ON a.id = r.automation_id
JOIN automation_versions v ON v.automation_id = a.id AND v.revision = COALESCE(r.revision, 1)
LEFT JOIN projects p ON p.id = v.project_id
WHERE r.id = ? AND r.status = 'spawning' AND a.archived_at IS NULL
  AND (a.enabled OR r.source<>'scheduled') AND NOT r.stop_requested AND NOT r.held
  AND (v.target='standalone' OR p.id IS NOT NULL AND p.archived_at IS NULL);

-- name: DeleteAutomation :execrows
DELETE FROM automations WHERE id = ? AND target='project';

-- name: AdvanceAutomationSchedule :execrows
UPDATE automations
SET last_run_at = ?, next_run_at = ?
WHERE automations.id = ? AND revision = ? AND event_trigger='' AND enabled = 1 AND next_run_at = sqlc.arg(expected_next)
  AND (target='standalone' OR EXISTS (SELECT 1 FROM projects p WHERE p.id = automations.project_id AND p.archived_at IS NULL));

-- name: ListDueAutomations :many
SELECT * FROM automations
WHERE event_trigger='' AND enabled = 1 AND next_run_at <= ?
  AND (target='standalone' OR EXISTS (SELECT 1 FROM projects p WHERE p.id = automations.project_id AND p.archived_at IS NULL))
ORDER BY next_run_at, id
LIMIT ?;

-- name: InsertAutomationRun :execrows
INSERT INTO automation_runs (
    id, automation_id, scheduled_for, session_id, status, attempt_count,
    claimed_at, lease_expires_at, started_at, finished_at, error_message,
    created_at, updated_at, revision, standalone, worktree_project_id
) VALUES (sqlc.arg(id), sqlc.arg(automation_id), sqlc.arg(scheduled_for),
          sqlc.arg(session_id), sqlc.arg(status), sqlc.arg(attempt_count),
          sqlc.arg(claimed_at), sqlc.arg(lease_expires_at), sqlc.arg(started_at),
          sqlc.arg(finished_at), sqlc.arg(error_message), sqlc.arg(created_at),
          sqlc.arg(updated_at),
          (SELECT revision FROM automations WHERE id = sqlc.arg(automation_id)),
          (SELECT target='standalone' FROM automations WHERE id = sqlc.arg(automation_id)),
          (SELECT CASE WHEN target='worktree' THEN project_id ELSE '' END FROM automations WHERE id=sqlc.arg(automation_id)))
ON CONFLICT (automation_id, scheduled_for) WHERE source='scheduled' AND event_input='' DO NOTHING;

-- name: GetAutomationRun :one
SELECT * FROM automation_runs
WHERE id = ?;

-- name: ListActiveAutomationRuns :many
SELECT * FROM automation_runs
WHERE status IN ('spawning', 'running')
ORDER BY scheduled_for, id;

-- name: GetAutomationRunByOccurrence :one
SELECT * FROM automation_runs
WHERE automation_id = ? AND scheduled_for = ? AND source='scheduled' AND event_input='';

-- name: ListAutomationRuns :many
SELECT * FROM automation_runs
WHERE automation_id = sqlc.arg(automation_id)
  AND (sqlc.arg(status_filter) = '' OR status = sqlc.arg(status_filter))
ORDER BY scheduled_for DESC, sequence DESC
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: CountAutomationRuns :one
SELECT COUNT(*)
FROM automation_runs
WHERE automation_id = sqlc.arg(automation_id)
  AND (sqlc.arg(status_filter) = '' OR status = sqlc.arg(status_filter));

-- name: ListLatestAutomationRuns :many
SELECT r.* FROM automation_runs r
WHERE r.automation_id IN (sqlc.slice('automation_ids'))
  AND r.id = (
      SELECT newest.id
      FROM automation_runs newest
      WHERE newest.automation_id = r.automation_id
      ORDER BY newest.scheduled_for DESC, newest.sequence DESC
      LIMIT 1
  )
ORDER BY r.automation_id;

-- name: GetNextClaimableAutomationRun :one
SELECT r.* FROM automation_runs r
JOIN automations a ON a.id = r.automation_id
LEFT JOIN projects p ON p.id = CASE WHEN r.worktree_project_id<>'' THEN r.worktree_project_id ELSE a.project_id END
WHERE r.status = 'pending' AND NOT r.held AND (r.standalone OR p.id IS NOT NULL AND p.archived_at IS NULL)
  AND a.archived_at IS NULL AND (a.enabled OR r.source<>'scheduled') AND NOT r.stop_requested
  AND NOT EXISTS (
      SELECT 1 FROM automation_runs active
      WHERE active.automation_id = r.automation_id
        AND active.status IN ('spawning', 'running')
  )
ORDER BY r.scheduled_for, r.sequence
LIMIT 1;

-- name: ClaimAutomationRun :execrows
UPDATE automation_runs
SET checkpoint='', status = 'spawning', attempt_count = attempt_count + 1,
    claimed_at = ?, lease_expires_at = ?, error_message = NULL, updated_at = ?
WHERE automation_runs.id = ? AND automation_runs.status = 'pending' AND NOT held
  AND NOT EXISTS (
      SELECT 1 FROM automation_runs active
      WHERE active.automation_id = automation_runs.automation_id
        AND active.id <> automation_runs.id
        AND active.status IN ('spawning', 'running')
  );

-- name: MarkAutomationRunRunning :execrows
UPDATE automation_runs
SET status = 'running', session_id = ?, started_at = ?,
    lease_expires_at = NULL, error_message = NULL, updated_at = ?
WHERE id = ? AND NOT stop_requested AND status = 'spawning';

-- name: CompleteAutomationRun :execrows
UPDATE automation_runs
SET status = 'completed', finished_at = ?, claimed_at = NULL,
    lease_expires_at = NULL, error_message = NULL, updated_at = ?
WHERE id = ? AND NOT stop_requested AND status = 'running' AND NOT standalone AND worktree_project_id='';

-- name: FailAutomationRun :execrows
UPDATE automation_runs
SET status = 'failed', finished_at = ?, claimed_at = NULL,
    lease_expires_at = NULL, error_message = ?, updated_at = ?
WHERE id = ? AND NOT stop_requested AND status IN ('spawning', 'running') AND NOT standalone AND worktree_project_id='';

-- name: SettleDeletedAutomationLaunch :exec
-- Permanent deletion would otherwise make an accepted launch look like a
-- claim that never created a session. Retain its outcome before losing the row.
UPDATE automation_runs
SET status = CASE WHEN (SELECT automation_launch_completed FROM sessions WHERE sessions.id = sqlc.arg(session_id))
                  THEN 'completed' ELSE 'failed' END,
    error_message = CASE WHEN (SELECT automation_launch_completed FROM sessions WHERE sessions.id = sqlc.arg(session_id))
                         THEN NULL ELSE 'Session deleted before automation launch completed' END,
    finished_at = sqlc.arg(now), updated_at = sqlc.arg(now),
    claimed_at = NULL, lease_expires_at = NULL
WHERE NOT stop_requested AND NOT standalone AND worktree_project_id='' AND status = 'spawning' AND id = (
    SELECT automation_run_id FROM sessions WHERE sessions.id = sqlc.arg(session_id) AND is_terminated = 1
);

-- name: ReleaseAutomationRun :execrows
UPDATE automation_runs
SET status = 'pending', held = held OR hold_on_release, hold_on_release = FALSE,
    claimed_at = NULL, lease_expires_at = NULL,
    error_message = ?, updated_at = ?
WHERE automation_runs.id = ? AND NOT stop_requested AND status = 'spawning' AND NOT standalone AND worktree_project_id=''
  AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);

-- name: GetAutomationReceipt :one
SELECT * FROM automation_requests WHERE request_id=?;

-- name: InsertAutomationReceipt :exec
INSERT INTO automation_requests(request_id, fingerprint, response) VALUES (?, ?, ?);

-- name: GetRunVersion :one
SELECT v.* FROM automation_versions v JOIN automation_runs r
ON v.automation_id=r.automation_id AND v.revision=r.revision WHERE r.id=?;

-- name: CaptureAutomationTurn :execrows
UPDATE automation_runs SET turn_result=?, session_id=sqlc.arg(session_id),
    started_at=sqlc.arg(started_at), updated_at=sqlc.arg(updated_at)
WHERE automation_runs.id=sqlc.arg(id) AND (standalone OR worktree_project_id<>'') AND turn_result='' AND status IN ('spawning','running')
AND EXISTS (SELECT 1 FROM sessions s WHERE s.id=sqlc.arg(session_id)
    AND s.automation_run_id=automation_runs.id AND s.automation_invocation AND COALESCE(s.project_id,'')=automation_runs.worktree_project_id);

-- name: RecordAutomationStage :execrows
UPDATE automation_runs SET stage=?, error_message=?, updated_at=sqlc.arg(updated_at),
    status=CASE WHEN sqlc.arg(final_status)<>'' THEN sqlc.arg(final_status) ELSE status END,
    finished_at=CASE WHEN sqlc.arg(final_status)<>'' THEN sqlc.arg(updated_at) ELSE finished_at END,
    claimed_at=CASE WHEN sqlc.arg(final_status)<>'' THEN NULL ELSE claimed_at END,
    lease_expires_at=CASE WHEN sqlc.arg(final_status)<>'' THEN NULL ELSE lease_expires_at END
WHERE automation_runs.id=sqlc.arg(id) AND (standalone OR worktree_project_id<>'') AND status IN ('spawning','running')
    AND attempt_count=sqlc.arg(attempt_count)
    AND (NOT stop_requested OR sqlc.arg(final_status)=''
        OR sqlc.arg(final_status)='cancelled' OR sqlc.arg(final_status)='completed')
    AND (sqlc.arg(final_status)='' OR
        (turn_result<>'' AND EXISTS (SELECT 1 FROM sessions s WHERE s.id=automation_runs.session_id
          AND s.automation_run_id=automation_runs.id AND s.is_terminated)) OR
        (turn_result='' AND session_id IS NULL AND NOT EXISTS
          (SELECT 1 FROM sessions s WHERE s.automation_run_id=automation_runs.id)));

-- name: RecoverInvocationClaim :execrows
UPDATE automation_runs SET status='pending', held=held OR hold_on_release, hold_on_release=FALSE,
    claimed_at=NULL, lease_expires_at=NULL, updated_at=?
WHERE automation_runs.id=? AND (standalone OR worktree_project_id<>'') AND status='spawning' AND NOT stop_requested AND attempt_count=?
  AND session_id IS NULL AND turn_result='' AND repository_pins='' AND NOT EXISTS
  (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);

-- name: PinAutomationRepositories :execrows
UPDATE automation_runs SET repository_pins=sqlc.arg(repository_pins), updated_at=sqlc.arg(updated_at)
WHERE automation_runs.id=sqlc.arg(id) AND status='spawning' AND NOT stop_requested AND repository_pins='' AND worktree_project_id<>''
  AND EXISTS (SELECT 1 FROM sessions s JOIN projects p ON p.id=s.project_id
    WHERE s.id=sqlc.arg(session_id) AND s.automation_run_id=automation_runs.id
      AND s.automation_invocation AND s.project_id=automation_runs.worktree_project_id
      AND NOT s.is_terminated AND s.provision_state='provisioning' AND p.archived_at IS NULL);

-- name: AutomationFeed :many
SELECT * FROM automation_runs
WHERE sequence < sqlc.arg(before_sequence)
ORDER BY sequence DESC LIMIT sqlc.arg(page_limit);

-- name: ArchiveAutomation :one
UPDATE automations SET archived_at=sqlc.narg(archived_at), enabled=FALSE, revision=revision+1, updated_at=sqlc.arg(updated_at)
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND (archived_at IS NULL) <> (sqlc.narg(archived_at) IS NULL)
RETURNING *;

-- name: HasCompletedAutomationAncestor :one
-- A retry may have been finalized while its cancelled descendants still
-- refer to the same failed original trigger.
WITH RECURSIVE ancestors(id, retry_of, status) AS (
    SELECT p.id, p.retry_of, p.status FROM automation_runs r
    JOIN automation_runs p ON p.id=r.retry_of WHERE r.id=sqlc.arg(id)
    UNION
    SELECT p.id, p.retry_of, p.status FROM ancestors JOIN automation_runs p ON p.id=ancestors.retry_of
)
SELECT EXISTS (SELECT 1 FROM ancestors WHERE status='completed');

-- name: QueueAutomationRequest :one
INSERT INTO automation_runs (id, automation_id, scheduled_for, status, created_at, updated_at,
    revision, standalone, worktree_project_id, source, request_id, retry_of, retry_context, event_input, mark_pending_override)
SELECT sqlc.arg(run_id), a.id, sqlc.arg(now), 'pending', sqlc.arg(now), sqlc.arg(now),
    a.revision, a.target='standalone', CASE WHEN a.target='worktree' THEN a.project_id ELSE '' END,
    sqlc.arg(source), sqlc.arg(request_id), sqlc.narg(retry_of), sqlc.arg(retry_context), sqlc.arg(event_input), sqlc.narg(mark_pending_override)
FROM automations a
WHERE a.id=sqlc.arg(automation_id) AND a.revision=sqlc.arg(revision) AND a.archived_at IS NULL
    AND (a.target='standalone' OR EXISTS (SELECT 1 FROM projects p WHERE p.id=a.project_id AND p.archived_at IS NULL))
ON CONFLICT(retry_of) DO NOTHING
RETURNING *;

-- name: ReleaseHeldAutomation :one
UPDATE automation_runs SET held=FALSE, hold_on_release=FALSE, released_from=COALESCE(released_from,revision), revision=sqlc.arg(current_revision),
    standalone=(SELECT target='standalone' FROM automations WHERE id=automation_runs.automation_id),
    worktree_project_id=(SELECT CASE WHEN target='worktree' THEN project_id ELSE '' END FROM automations WHERE id=automation_runs.automation_id),
    retry_context=sqlc.arg(retry_context),
    stage='released', updated_at=sqlc.arg(updated_at)
WHERE automation_runs.id=sqlc.arg(id) AND held AND status='pending'
RETURNING *;

-- name: SkipHeldAutomation :one
UPDATE automation_runs SET held=FALSE, status='skipped', stage='skipped', error_message=?, finished_at=?, updated_at=?
WHERE id=? AND held AND status='pending'
RETURNING *;

-- name: RequestAutomationStop :one
-- Reserving a session checks GetAutomationDispatch in the same writer. With
-- no reservation the claim can be cancelled immediately, even inside its lease.
UPDATE automation_runs SET stop_requested=TRUE, updated_at=sqlc.arg(now), stage='stopping',
    session_id=COALESCE(session_id, (SELECT s.id FROM sessions s WHERE s.automation_run_id=automation_runs.id))
WHERE automation_runs.id=sqlc.arg(id) AND attempt_count=sqlc.arg(attempt_count)
    AND status IN ('pending','spawning','running') AND NOT held AND NOT stop_requested
    AND (turn_result='' OR stage='compacting')
    AND (automation_runs.status<>'running' OR EXISTS (
        SELECT 1 FROM sessions s WHERE s.id=automation_runs.session_id
            AND s.automation_run_id=automation_runs.id AND NOT s.is_terminated))
    AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.automation_run_id=automation_runs.id AND s.is_terminated)
RETURNING *;

-- name: CancelAutomationRun :one
UPDATE automation_runs SET status='cancelled', stage='cancelled', error_message=NULL,
    finished_at=?, updated_at=?, claimed_at=NULL, lease_expires_at=NULL
WHERE automation_runs.id=? AND attempt_count=? AND stop_requested AND status IN ('pending','spawning','running')
    AND ((session_id IS NULL AND status<>'running' AND repository_pins='' AND turn_result=''
        AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.automation_run_id=automation_runs.id))
    OR (NOT standalone AND worktree_project_id='' AND EXISTS (SELECT 1 FROM sessions s
        WHERE s.id=automation_runs.session_id AND s.automation_run_id=automation_runs.id AND s.is_terminated)))
RETURNING *;

-- name: UncertainAutomationStop :exec
UPDATE automation_runs SET stage='stop_uncertain', error_message=?, updated_at=?
WHERE id=? AND attempt_count=? AND stop_requested AND status IN ('spawning','running');

-- name: HasHeldAutomationRuns :one
SELECT EXISTS(SELECT 1 FROM automation_runs WHERE automation_id=? AND held);

-- name: AutomationOwnsSession :one
-- Mirror the automation_owner_delete trigger before any batched history drains.
SELECT EXISTS (
    SELECT 1 FROM sessions s JOIN automation_runs r ON r.id=s.automation_run_id
    WHERE s.id=? AND r.status IN ('spawning','running')
        AND (r.stop_requested OR (s.automation_invocation AND (r.standalone OR r.worktree_project_id<>'')))
);

-- name: BindAutomationTurn :execrows
UPDATE automation_runs SET chat_turn_id=sqlc.arg(turn_id)
WHERE automation_runs.id=sqlc.arg(run_id) AND status='spawning' AND chat_turn_id='' AND NOT stop_requested
AND (checkpoint='' OR EXISTS (SELECT 1 FROM automations a
    WHERE a.id=automation_runs.automation_id AND a.checkpoint_generation=json_extract(automation_runs.checkpoint,'$.generation')
        AND (NOT a.continue_conversation OR automation_runs.conversation_binding<>'')))
AND EXISTS (SELECT 1 FROM conversation_turns t WHERE t.id=sqlc.arg(turn_id)
    AND t.handled_by_session_id=sqlc.arg(owner_id) AND t.handled_by_review_id IS NULL)
AND EXISTS (SELECT 1 FROM sessions s WHERE s.id=sqlc.arg(owner_id)
    AND s.automation_run_id=automation_runs.id AND s.automation_invocation AND NOT s.is_terminated);

-- name: SetAutomationCheckpoint :exec
UPDATE automation_runs SET checkpoint=? WHERE id=?;

-- name: AdvanceAutomationCheckpoint :one
UPDATE automations SET checkpoint_files=?, checkpoint_conversation=?, checkpoint_generation=checkpoint_generation+1
WHERE id=? AND checkpoint_generation=? AND checkpoint_name=? AND (checkpoint_name<>'' OR continue_conversation)
RETURNING *;

-- name: InsertAutomationCheckpointFile :exec
INSERT INTO automation_checkpoint_files(run_id,name,ref,content) VALUES(?,?,?,?);

-- name: GetAutomationCheckpointFile :one
SELECT f.* FROM automation_checkpoint_files f JOIN automation_runs r ON r.id=f.run_id
WHERE r.automation_id=? AND f.run_id=? AND f.name=?;

-- name: RegisteredCheckpointArtifact :one
SELECT a.id FROM session_artifacts a
JOIN sessions s ON a.session_id=s.id
JOIN automation_runs r ON s.automation_run_id=r.id
JOIN session_artifact_versions v ON v.session_id=s.id AND v.path=a.path
JOIN conversation_turns t ON t.id=r.chat_turn_id AND t.handled_by_session_id=s.id
JOIN conversations c ON c.id=t.conversation_id AND c.current_session_id=s.id AND c.active_branch_id=t.branch_id
WHERE a.session_id=? AND a.path=? AND a.registered_at IS NOT NULL
    AND v.version=? AND v.sha256=? AND v.size=?
    AND r.id=? AND s.automation_invocation AND NOT s.is_terminated
    AND t.state='running' AND t.handled_by_review_id IS NULL
    AND r.turn_result='' AND NOT r.stop_requested
    AND r.status IN ('spawning','running') AND (r.session_id IS NULL OR r.session_id=s.id);

-- name: HasPendingAutomationRetry :one
-- Follow cancelled retries too. A later retry may still be pending or held.
WITH RECURSIVE retry_chain(id, status) AS (
    SELECT r.id, r.status FROM automation_runs r WHERE r.id=sqlc.arg(id)
    UNION
    SELECT r.id, r.status FROM retry_chain JOIN automation_runs r ON r.retry_of=retry_chain.id
)
SELECT EXISTS (SELECT 1 FROM retry_chain WHERE status='pending');

-- name: RetryCheckpointFinalization :one
UPDATE automation_runs SET status='completed', stage='completed', error_message=NULL, checkpoint=?, updated_at=?
WHERE automation_runs.id=? AND status='failed' AND stage='checkpoint-finalize' AND NOT stop_requested
    AND NOT EXISTS (SELECT 1 FROM automation_runs other WHERE other.automation_id=automation_runs.automation_id
        AND other.status IN ('spawning','running'))
RETURNING *;

-- name: BindAutomationConversation :execrows
UPDATE automation_runs SET conversation_binding=?
WHERE automation_runs.id=? AND status='spawning' AND NOT stop_requested AND conversation_binding=''
    AND EXISTS (SELECT 1 FROM automations a WHERE a.id=automation_runs.automation_id
        AND a.continue_conversation AND a.checkpoint_generation=json_extract(automation_runs.checkpoint,'$.generation'))
    AND EXISTS (SELECT 1 FROM sessions s WHERE s.id=sqlc.arg(owner_id)
        AND s.automation_run_id=automation_runs.id AND s.automation_invocation AND NOT s.is_terminated);

-- name: AutomationCheckpointTurn :one
-- One assigned successful worker turn, optionally followed by a provider compaction.
SELECT t.provider_turn_id, c.model_reroute_json, c.compacted_at, c.id AS conversation_id,
    c.active_branch_id, s.is_terminated,
    (SELECT count(*) FROM conversation_turns other WHERE other.conversation_id=c.id AND other.id<>t.id) AS extra_turns
FROM conversation_turns t
JOIN conversations c ON c.id=t.conversation_id AND c.active_branch_id=t.branch_id
JOIN sessions s ON s.id=c.current_session_id AND t.handled_by_session_id=s.id
JOIN automation_runs r ON r.id=s.automation_run_id AND r.session_id=s.id AND r.chat_turn_id=t.id
WHERE r.id=? AND s.automation_invocation AND s.automation_launch_completed
    AND t.state='completed' AND t.rolled_back_at IS NULL AND t.handled_by_review_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM conversation_activities a WHERE a.conversation_id=c.id
        AND a.kind IN ('approval','user_input') AND a.status='pending');

-- name: AutomationHasOffModelReroute :one
-- The latest display value can return to the original model before the
-- scheduler runs. Check every substitution on this candidate branch.
SELECT EXISTS (
    SELECT 1 FROM conversation_provider_events e
    WHERE e.conversation_id = sqlc.arg(conversation_id) AND e.branch_id = sqlc.arg(branch_id) AND e.session_id = sqlc.arg(session_id)
      AND e.method = 'model.rerouted'
      AND COALESCE(json_extract(e.payload_json, '$.providerConversationId'), '') IN ('', CAST(sqlc.arg(thread_id) AS TEXT))
      AND json_extract(e.payload_json, '$.reroute.ToModel') IS NOT CAST(sqlc.arg(expected_model) AS TEXT)
);

-- name: AutomationCompactionTurn :one
-- The marker and successful settlement must belong to the same additional
-- provider turn on the worker branch. A compact/start reply proves neither.
SELECT t.provider_turn_id, t.state,
    EXISTS (SELECT 1 FROM conversation_provider_events e
        WHERE e.conversation_id=t.conversation_id AND e.branch_id=t.branch_id
        AND e.session_id=t.handled_by_session_id AND e.method='thread.compacted'
        AND json_extract(e.payload_json,'$.providerTurnId')=t.provider_turn_id
        AND COALESCE(json_extract(e.payload_json,'$.providerConversationId'),'') IN ('',b.provider_conversation_id)
        AND EXISTS (SELECT 1 FROM conversation_provider_events done
            WHERE done.conversation_id=e.conversation_id AND done.branch_id=e.branch_id AND done.session_id=e.session_id
            AND done.method='turn.completed' AND json_extract(done.payload_json,'$.turnState')='completed'
            AND json_extract(done.payload_json,'$.error') IS NULL
            AND json_extract(done.payload_json,'$.providerTurnId')=t.provider_turn_id
            AND COALESCE(json_extract(done.payload_json,'$.providerConversationId'),'') IN ('',b.provider_conversation_id))) AS marked,
    EXISTS (SELECT 1 FROM conversation_messages m WHERE m.turn_id=t.id AND m.role IN ('user','assistant')) AS has_messages
FROM conversation_turns t JOIN conversation_branches b ON b.id=t.branch_id
WHERE t.conversation_id=? AND t.branch_id=? AND t.handled_by_session_id=? AND t.id<>?
    AND t.handled_by_review_id IS NULL AND t.rolled_back_at IS NULL AND t.provider_turn_id<>'';
