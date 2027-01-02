-- name: InsertProjectWorkQueue :exec
INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES(?,?,?) ON CONFLICT DO NOTHING;

-- name: GetProjectWorkQueue :one
SELECT * FROM project_work_queues WHERE project_id=?;

-- name: ListScheduledWorkQueues :many
-- An empty list requests the startup or safety sweep. Filter before the
-- correlated eligibility checks, including recovery for stopped projects.
SELECT * FROM project_work_queues q
WHERE (CAST(sqlc.arg(project_ids) AS TEXT) = '[]'
       OR q.project_id IN (SELECT value FROM json_each(sqlc.arg(project_ids))))
AND (running=TRUE OR EXISTS(SELECT 1 FROM work_queue_state_notices n WHERE n.project_id=q.project_id AND (n.published=FALSE OR n.running=FALSE AND n.stage<3)) OR EXISTS(SELECT 1 FROM work_queue_items i WHERE i.project_id=q.project_id AND i.state='in_progress') OR EXISTS(SELECT 1 FROM work_queue_followup_owners f JOIN work_queue_items i ON i.id=f.item_id WHERE i.project_id=q.project_id) OR EXISTS(SELECT 1 FROM work_queue_items i WHERE i.project_id=q.project_id AND i.state='completed' AND i.outcome='completed' AND json_extract(i.settings_json,'$.autoMerge')=TRUE AND i.error LIKE 'Manual intervention required:%')) ORDER BY q.updated_at,q.project_id LIMIT 1000;

-- name: UpdateProjectWorkQueue :execrows
UPDATE project_work_queues SET running=?,generation=generation+1,revision=revision+1,completion_rule=?,error='',updated_at=? WHERE project_id=? AND revision=?;

-- name: SetProjectWorkQueueError :exec
UPDATE project_work_queues SET error=sqlc.arg(error),revision=revision+1,updated_at=sqlc.arg(updated_at) WHERE project_id=sqlc.arg(project_id) AND error<>sqlc.arg(error);

-- name: InsertWorkQueueLane :exec
INSERT INTO work_queue_lanes(id,project_id,name,position,max_concurrency,created_at) VALUES(?,?,?,?,?,?);

-- name: ListWorkQueueLanes :many
SELECT * FROM work_queue_lanes WHERE project_id=? AND completed=FALSE ORDER BY position,id;

-- name: UpdateWorkQueueLane :execrows
UPDATE work_queue_lanes SET name=?, max_concurrency=?, paused=?
WHERE id=? AND project_id=? AND completed=FALSE;

-- name: RenameWorkQueueLane :execrows
UPDATE work_queue_lanes SET name=? WHERE id=? AND project_id=? AND completed=FALSE;

-- name: SetWorkQueueLanePaused :execrows
UPDATE work_queue_lanes SET paused=? WHERE id=? AND project_id=? AND completed=FALSE;

-- name: SetWorkQueueLaneConcurrency :execrows
UPDATE work_queue_lanes SET max_concurrency=? WHERE id=? AND project_id=? AND completed=FALSE;

-- name: DeleteEmptyWorkQueueLane :execrows
DELETE FROM work_queue_lanes WHERE work_queue_lanes.id=sqlc.arg(id) AND work_queue_lanes.project_id=sqlc.arg(project_id) AND completed=FALSE
AND NOT EXISTS(SELECT 1 FROM work_queue_items WHERE lane_id=sqlc.arg(id))
AND (SELECT COUNT(*) FROM work_queue_lanes WHERE project_id=sqlc.arg(project_id) AND completed=FALSE)>1;

-- name: InsertWorkQueueItem :exec
INSERT INTO work_queue_items(task_group_id,id,project_id,lane_id,position,title,category,draft,prompt,settings_json,attachments_json,creation_hash,raised_by_session_id,raised_by_name,raised_by_run_id,parallelisable,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?);

-- name: GetWorkQueueItem :one
SELECT * FROM work_queue_items WHERE id=?;

-- name: WorkQueueSupervisor :one
-- A stop suspends delivery without transferring ownership. Select the
-- supervisor before checking whether its controller can receive input.
SELECT s.id, s.activity_state, s.hibernated_at FROM work_queue_items i
JOIN sessions s ON s.project_id = i.project_id
WHERE i.id = ? AND i.orchestrator_id <> ''
 AND s.kind = 'orchestrator' AND s.is_terminated = FALSE
ORDER BY (s.id = i.orchestrator_id) DESC, s.created_at DESC, s.updated_at DESC, s.id DESC
LIMIT 1;

-- name: FindWorkQueueItemForSession :one
-- Look up the indexed lead and launch request separately. The parent owns
-- an agent's launch request, including the interval before the lead binds.
SELECT i.* FROM sessions s
LEFT JOIN sessions p ON p.id=s.task_parent_id
JOIN work_queue_items i ON i.rowid IN (
    SELECT bound.rowid FROM work_queue_items bound
    WHERE bound.lead_session_id<>'' AND bound.lead_session_id IN (s.id,s.task_parent_id)
    UNION ALL
    SELECT launching.rowid FROM work_queue_items launching
    WHERE launching.id=substr(COALESCE(p.client_request_id,s.client_request_id),length('work:queue-lead-')+1)
      AND COALESCE(p.client_request_id,s.client_request_id)='work:queue-lead-'||launching.id
)
WHERE s.id=sqlc.arg(session_id) LIMIT 1;

-- name: ListInheritedQueueReviewers :many
-- The launch request identifies the queue item even before its lead ID is saved.
SELECT s.id, s.harness, s.auto_review_enabled, i.settings_json, p.config
FROM json_each(?) AS ids
JOIN sessions s ON s.id = ids.value
JOIN work_queue_items i ON i.id = substr(s.client_request_id, length('work:queue-lead-') + 1)
JOIN projects p ON p.id = s.project_id
WHERE s.client_request_id GLOB 'work:queue-lead-*' AND s.task_parent_id IS NULL;

-- name: ListProjectWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=?
ORDER BY CASE state WHEN 'in_progress' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END,CASE WHEN state='completed' THEN completed_at END DESC,position,id LIMIT 1001;

-- name: ListActiveAndFailedWorkQueueItems :many
-- Disjoint states let SQLite use the two ordered partial indexes.
SELECT * FROM work_queue_items
WHERE work_queue_items.project_id=sqlc.arg(project_id)
  AND (state='in_progress' OR (state='pending' AND error<>'' AND attempt<>''))
UNION ALL
SELECT * FROM work_queue_items
WHERE work_queue_items.project_id=sqlc.arg(project_id)
  AND state='completed' AND outcome='completed' AND json_extract(settings_json,'$.autoMerge')=TRUE
  AND (error LIKE 'Manual intervention required:%' OR
       (cancel_requested=FALSE AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=work_queue_items.lead_session_id AND pr.pr_state IN ('open','draft'))))
ORDER BY created_at,id;

-- name: ListActiveWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=? AND state='in_progress' ORDER BY created_at,id;

-- name: ListWorkQueueFollowupOwners :many
-- Narrow the outer scan to indexed candidates before testing live ownership.
SELECT * FROM work_queue_items WHERE project_id=?
AND state='completed' AND outcome='completed' AND json_extract(settings_json,'$.autoMerge')=TRUE
AND lead_session_id<>'' AND EXISTS (SELECT 1 FROM work_queue_followup_owners owners WHERE owners.item_id=work_queue_items.id)
ORDER BY created_at,id;

-- name: CancelCompletedWorkQueueFollowup :execrows
UPDATE work_queue_items SET cancel_requested=TRUE,runtime_failures=0,revision=revision+1,updated_at=sqlc.arg(now)
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND state='completed' AND outcome='completed'
 AND id IN (SELECT item_id FROM work_queue_followup_owners);

-- name: SetWorkQueueFollowupError :execrows
-- Only the current completed lead may change this diagnostic. Workflow/history
-- fields are deliberately outside this mutation, and identical errors are no-ops.
UPDATE work_queue_items SET error=sqlc.arg(error),runtime_failures=sqlc.arg(runtime_failures),
 followup_failure_revision=CASE WHEN sqlc.arg(error) LIKE 'Manual intervention required:%' THEN revision+1 ELSE followup_failure_revision END,
 revision=revision+1,updated_at=sqlc.arg(now)
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND lead_session_id=sqlc.arg(lead_session_id)
 AND state='completed' AND outcome='completed' AND json_extract(settings_json,'$.autoMerge')=TRUE
 AND (error<>sqlc.arg(error) OR runtime_failures<>sqlc.arg(runtime_failures));

-- name: NextWorkQueueItemPosition :one
SELECT CAST(COALESCE(MAX(position),0)+1024 AS INTEGER) FROM work_queue_items WHERE lane_id=?;

-- name: CountPendingWorkQueueItems :one
SELECT COUNT(*) FROM work_queue_items WHERE project_id=? AND state<>'completed';

-- name: EditPendingWorkQueueItem :execrows
UPDATE work_queue_items SET task_group_id=?,title=?,category=?,draft=?,prompt=?,settings_json=?,attachments_json=?,parallelisable=?,lane_id=?,position=?,error=?,runtime_failures=0,revision=revision+1,updated_at=? WHERE id=? AND project_id=? AND state='pending' AND revision=?;

-- name: DeletePendingWorkQueueItem :execrows
DELETE FROM work_queue_items WHERE id=? AND project_id=? AND state='pending' AND revision=?
AND NOT EXISTS(SELECT 1 FROM work_queue_dependencies d WHERE d.dependency_id=work_queue_items.id);

-- name: ListWorkQueueStartCandidate :many
-- A negative read avoids the writer. The claim independently selects the
-- current winner under the write lock, including any intervening changes.
SELECT id FROM work_queue_start_candidates
WHERE project_id=sqlc.arg(project_id) AND pr_review_enabled=CAST(sqlc.arg(pr_review_enabled) AS BOOLEAN)
ORDER BY position,created_at,id LIMIT 1;

-- name: RejectWorkflowStart :execrows
UPDATE work_queue_items SET error=sqlc.arg(error),revision=revision+1,updated_at=sqlc.arg(now)
WHERE work_queue_items.id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND work_queue_items.id IN
(SELECT c.id FROM work_queue_start_candidates c WHERE c.project_id=sqlc.arg(project_id)
 AND c.pr_review_enabled=CAST(sqlc.arg(pr_review_enabled) AS BOOLEAN));

-- name: ClaimNextWorkQueueItem :one
UPDATE work_queue_items SET state='in_progress',phase='starting',attempt=sqlc.arg(attempt),dispatch_id=sqlc.arg(dispatch_id),dispatch_accepted=FALSE,orchestrator_id='',error='',revision=revision+1,started_at=sqlc.arg(now),updated_at=sqlc.arg(now)
WHERE work_queue_items.id=sqlc.arg(checked_id) AND revision=sqlc.arg(checked_revision)
 AND id=(SELECT c.id FROM work_queue_start_candidates c
 WHERE c.project_id=sqlc.arg(project_id) AND c.pr_review_enabled=CAST(sqlc.arg(pr_review_enabled) AS BOOLEAN)
 ORDER BY c.position,c.created_at,c.id LIMIT 1) RETURNING *;

-- name: UpdateWorkQueueItemWorkflow :execrows
UPDATE work_queue_items SET original_lane_id=CASE WHEN sqlc.arg(state)='completed' THEN lane_id ELSE original_lane_id END,
 lane_id=CASE WHEN sqlc.arg(state)='completed' THEN (SELECT id FROM work_queue_lanes WHERE project_id=work_queue_items.project_id AND completed=TRUE) ELSE lane_id END,
 state=sqlc.arg(state),phase=sqlc.arg(phase),outcome=sqlc.arg(outcome),error=sqlc.arg(error),lead_session_id=sqlc.arg(lead_session_id),orchestrator_id=sqlc.arg(orchestrator_id),attempt=sqlc.arg(attempt),dispatch_id=sqlc.arg(dispatch_id),dispatch_accepted=sqlc.arg(dispatch_accepted),cancel_requested=sqlc.arg(cancel_requested),resume_generation=sqlc.arg(resume_generation),runtime_failures=sqlc.arg(runtime_failures),revision=revision+1,updated_at=sqlc.arg(updated_at),started_at=sqlc.arg(started_at),completed_at=sqlc.arg(completed_at)
WHERE work_queue_items.id=sqlc.arg(id) AND state<>'completed' AND revision=sqlc.arg(revision);

-- name: ReleaseCancelledQueueLead :execrows
-- Release manual input only. The cancelled outcome, receipts and completed
-- lane remain terminal, including for dependency and PR-cycle admission.
UPDATE work_queue_items SET cancel_requested=FALSE,revision=revision+1,updated_at=sqlc.arg(now)
WHERE lead_session_id=sqlc.arg(task_id) AND state='completed' AND phase='completed'
 AND outcome='cancelled' AND cancel_requested=TRUE;

-- name: ReopenWorkQueueItemForPR :execrows
-- Successful auto-merge items have no open PRs at completion. A new tracked PR
-- admits another cycle on the same lead, without replaying its launch request.
UPDATE work_queue_items SET lane_id=sqlc.arg(lane_id),state='in_progress',phase='running',outcome='',error='',completed_at=NULL,
 pr_cycle=pr_cycle+1,runtime_failures=0,followup_failure_revision=0,revision=revision+1,updated_at=sqlc.arg(now)
WHERE work_queue_items.id=sqlc.arg(id) AND work_queue_items.revision=sqlc.arg(revision)
 AND state='completed' AND outcome='completed' AND cancel_requested=FALSE AND NOT obsolete_agents
 AND error NOT LIKE 'Manual intervention required:%'
 AND NOT EXISTS(SELECT 1 FROM task_cost_holds WHERE task_id=work_queue_items.lead_session_id)
 AND NOT EXISTS(SELECT 1 FROM work_queue_unretired_failed_inputs f WHERE f.item_id=work_queue_items.id)
 AND json_extract(settings_json,'$.autoMerge')=TRUE
 AND EXISTS(SELECT 1 FROM work_queue_lanes l WHERE l.id=sqlc.arg(lane_id) AND l.project_id=work_queue_items.project_id AND l.completed=FALSE AND l.paused=FALSE)
 AND EXISTS(SELECT 1 FROM project_work_queues q JOIN projects p ON p.id=q.project_id
            WHERE q.project_id=work_queue_items.project_id AND q.running=TRUE
              AND q.generation=sqlc.arg(generation) AND p.archived_at IS NULL)
 AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=work_queue_items.lead_session_id
            AND s.project_id=work_queue_items.project_id AND s.is_terminated=FALSE
            AND s.task_agent_locked=FALSE AND s.task_agent_archived=FALSE)
 AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=work_queue_items.lead_session_id AND pr.pr_state IN ('open','draft'))
 AND NOT EXISTS(SELECT 1 FROM work_queue_pauses p WHERE p.item_id=work_queue_items.id)
 AND NOT EXISTS(SELECT 1 FROM work_queue_items active
                WHERE active.lane_id=sqlc.arg(lane_id) AND active.state='in_progress');

-- name: ListPendingWorkQueueLaneItems :many
SELECT * FROM work_queue_items WHERE lane_id=? AND state='pending' ORDER BY position,created_at,id;

-- name: SetPendingWorkQueueItemPosition :execrows
UPDATE work_queue_items SET lane_id=?,position=?,revision=revision+1,updated_at=? WHERE id=? AND state='pending' AND revision=?;

-- name: FindWorkQueueItemForRequest :one
-- Resolve the endpoints once, then probe the dispatch, assigned lead and
-- item ID indexes. A launch can belong to an item before its lead is saved.
-- Separate equality probes avoid building temporary IN lists. Casting the
-- bound ID prevents a fresh plan per binding on databases with statistics.
-- Keep the longest matching ID, breaking ties in the old table scan order.
SELECT i.* FROM coordination_work_requests w
LEFT JOIN sessions caller ON caller.id = w.caller_session_id
LEFT JOIN sessions target ON target.id = w.target_session_id
CROSS JOIN work_queue_items i
WHERE w.id = CAST(sqlc.arg(request_id) AS TEXT) AND (
    (i.dispatch_id <> '' AND i.dispatch_id = w.id)
 OR (i.lead_session_id <> '' AND i.lead_session_id = caller.id)
 OR (i.lead_session_id <> '' AND i.lead_session_id = target.id)
 OR (i.lead_session_id <> '' AND i.lead_session_id = caller.task_parent_id)
 OR (i.lead_session_id <> '' AND i.lead_session_id = target.task_parent_id)
 OR (i.id = substr(w.id, length('queue-lead-') + 1)
     AND w.id = 'queue-lead-' || i.id)
 OR (i.id = substr(caller.client_request_id, length('work:queue-lead-') + 1)
     AND caller.client_request_id = 'work:queue-lead-' || i.id)
 OR (i.id = substr(target.client_request_id, length('work:queue-lead-') + 1)
     AND target.client_request_id = 'work:queue-lead-' || i.id)
)
ORDER BY length(i.id) DESC, i.rowid LIMIT 1;

-- name: ListUnfinishedQueueAttention :many
-- Restrict cancellation to one ID range. The store checks the exact producer,
-- item and boundary before settling anything, including overlapping item IDs.
SELECT * FROM coordination_work_requests
WHERE id >= 'queue-attention-' || sqlc.arg(item_id) || '-'
 AND id < 'queue-attention-' || sqlc.arg(item_id) || '.'
 AND length(id) = length('queue-attention-' || sqlc.arg(item_id) || '-') + 24
 AND phase <> 'finished' AND wake_state = 'unavailable'
 AND operation = 'send' AND caller_session_id = target_session_id;

-- name: ListWorkQueueOwnedRequests :many
SELECT w.* FROM coordination_work_requests w
LEFT JOIN sessions caller ON caller.id = w.caller_session_id
LEFT JOIN sessions target ON target.id = w.target_session_id
JOIN work_queue_items i ON i.id = sqlc.arg(item_id)
WHERE w.id = 'queue-lead-' || i.id
 OR caller.id = i.lead_session_id OR target.id = i.lead_session_id
 OR caller.task_parent_id = i.lead_session_id OR target.task_parent_id = i.lead_session_id
 OR caller.client_request_id = 'work:queue-lead-' || i.id
 OR target.client_request_id = 'work:queue-lead-' || i.id
ORDER BY w.created_at, w.id;

-- name: ListFailedWorkQueueInputs :many
SELECT w.* FROM coordination_work_requests w
WHERE w.id IN (SELECT request_id FROM work_queue_unretired_failed_inputs WHERE item_id=sqlc.arg(item_id))
ORDER BY w.created_at,w.id LIMIT 1001;

-- name: UncertainWorkQueueInput :one
SELECT w.id FROM coordination_work_requests w
LEFT JOIN sessions caller ON caller.id = w.caller_session_id
LEFT JOIN sessions target ON target.id = w.target_session_id
JOIN work_queue_items i ON i.id = sqlc.arg(item_id)
WHERE (
 (substr(w.id,1,length('queue-attention-' || i.id || '-')) = 'queue-attention-' || i.id || '-'
  AND length(w.id) = length('queue-attention-' || i.id || '-') + 24)
 OR w.id = 'queue-lead-' || i.id
 OR caller.id = i.lead_session_id OR target.id = i.lead_session_id
 OR caller.task_parent_id = i.lead_session_id OR target.task_parent_id = i.lead_session_id
 OR caller.client_request_id = 'work:queue-lead-' || i.id
 OR target.client_request_id = 'work:queue-lead-' || i.id
)
 AND w.phase = 'finished' AND w.outcome = 'delivery_unknown'
LIMIT 1;

-- name: GetWorkQueueContinuation :one
SELECT replacement_request_id FROM work_queue_continuations WHERE original_request_id = ?;

-- name: InsertWorkQueueContinuation :exec
INSERT INTO work_queue_continuations(original_request_id,replacement_request_id,item_id,generation,created_at)
VALUES (?, ?, ?, ?, ?);

-- name: SuppressWorkQueueCallback :exec
UPDATE coordination_work_requests SET wake_state = 'unavailable', wake_error = 'Managed by project work queue'
WHERE id = ? AND wake_state = 'pending';

-- name: ForwardWorkQueueContinuation :execrows
UPDATE coordination_work_requests SET phase = 'finished', outcome = sqlc.arg(outcome), result_excerpt = sqlc.arg(result_excerpt),
 error_message = sqlc.arg(error_message), target_turn_id = sqlc.arg(target_turn_id), target_launch_id = sqlc.arg(target_launch_id),
 target_native_id = sqlc.arg(target_native_id), target_provider_turn_id = sqlc.arg(target_provider_turn_id), target_mode = sqlc.arg(target_mode),
 accepted_at = sqlc.arg(accepted_at), completed_at = sqlc.arg(completed_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(original_id) AND phase <> 'finished';

-- name: SaveWorkQueuePause :exec
INSERT INTO work_queue_pauses(item_id,generation,snapshot_json) VALUES (?,?,?) ON CONFLICT DO NOTHING;

-- name: GetWorkQueuePause :one
SELECT snapshot_json FROM work_queue_pauses WHERE item_id = ? ORDER BY generation DESC LIMIT 1;

-- name: CarryImplementationShutdownPauses :exec
-- Only daemon shutdown advances the epoch without changing intent. Carry
-- current captures atomically with that advance, never across Stop/Start.
UPDATE work_queue_pauses
SET generation=generation+1, snapshot_json=json_set(snapshot_json,'$.generation',generation+1)
WHERE generation>0 AND json_extract(snapshot_json,'$.generation')=generation
 AND (item_id,generation) IN (
   SELECT i.id,q.generation FROM work_queue_items i
   JOIN project_work_queues q ON q.project_id=i.project_id
   WHERE q.project_id=sqlc.arg(project_id) AND q.running=1
    AND i.state='in_progress' AND i.phase='paused' AND i.cancel_requested=0
    AND COALESCE(json_extract(i.settings_json,'$.taskType'),'') IN ('','implementation')
    AND COALESCE(json_extract(i.settings_json,'$.workflowRef'),'')=''
    AND COALESCE(json_extract(i.settings_json,'$.workflowSnapshot'),'')=''
 );

-- name: AdvanceWorkQueueEpoch :one
UPDATE project_work_queues SET generation=generation+1, revision=revision+1, updated_at=? WHERE project_id=? RETURNING *;

-- name: ClearWorkQueuePause :exec
DELETE FROM work_queue_pauses WHERE item_id=?;

-- name: MarkWorkQueuePauseStopped :execrows
UPDATE work_queue_pauses SET snapshot_json=json_set(snapshot_json,'$.stopped',json('true'))
WHERE item_id=? AND generation=? AND COALESCE(json_extract(snapshot_json,'$.stopped'),FALSE)=FALSE;

-- name: MarkWorkQueuePauseResuming :execrows
UPDATE work_queue_pauses SET snapshot_json=json_set(snapshot_json,'$.stopped',json('false'))
WHERE item_id=? AND generation=? AND json_extract(snapshot_json,'$.stopped')=TRUE;

-- name: CompleteWorkQueueFollowupCancellation :execrows
UPDATE work_queue_pauses SET snapshot_json=json_set(snapshot_json,'$.cancelled',json('true'))
WHERE work_queue_pauses.item_id=sqlc.arg(item_id) AND work_queue_pauses.generation=sqlc.arg(generation)
 AND work_queue_pauses.generation=(SELECT MAX(p.generation) FROM work_queue_pauses p WHERE p.item_id=work_queue_pauses.item_id)
 AND work_queue_pauses.item_id NOT IN (SELECT live.item_id FROM work_queue_followup_live_owners live)
 AND json_extract(snapshot_json,'$.stopped')=TRUE AND COALESCE(json_extract(snapshot_json,'$.cancelled'),FALSE)=FALSE
 AND EXISTS(SELECT 1 FROM work_queue_items i WHERE i.id=work_queue_pauses.item_id
   AND i.revision=sqlc.arg(revision) AND i.lead_session_id=sqlc.arg(lead_session_id)
   AND i.state='completed' AND i.outcome='completed' AND i.cancel_requested=TRUE
   AND json_extract(i.settings_json,'$.autoMerge')=TRUE);

-- name: InvalidateWorkQueueFollowupCancellation :execrows
UPDATE work_queue_pauses SET snapshot_json=json_set(snapshot_json,'$.cancelled',json('false'),'$.stopped',json('false'))
WHERE work_queue_pauses.item_id=sqlc.arg(item_id) AND work_queue_pauses.generation=sqlc.arg(generation)
 AND work_queue_pauses.generation=(SELECT MAX(p.generation) FROM work_queue_pauses p WHERE p.item_id=work_queue_pauses.item_id)
 AND work_queue_pauses.item_id IN (SELECT live.item_id FROM work_queue_followup_live_owners live)
 AND (json_extract(snapshot_json,'$.stopped')=TRUE OR json_extract(snapshot_json,'$.cancelled')=TRUE)
 AND EXISTS(SELECT 1 FROM work_queue_items i WHERE i.id=work_queue_pauses.item_id
   AND i.revision=sqlc.arg(revision) AND i.lead_session_id=sqlc.arg(lead_session_id)
   AND i.state='completed' AND i.outcome='completed' AND i.cancel_requested=TRUE
   AND json_extract(i.settings_json,'$.autoMerge')=TRUE);

-- name: AgentCanManageWorkQueueDraft :one
SELECT EXISTS(SELECT 1 FROM sessions s JOIN projects p ON p.id=s.project_id
 WHERE s.id=sqlc.arg(actor) AND NOT s.automation_invocation AND s.project_id=sqlc.arg(project_id)
 AND s.is_terminated=FALSE AND s.task_agent_locked=FALSE AND s.task_agent_archived=FALSE
 AND p.archived_at IS NULL);

-- name: RecordWorkQueueDraftMutation :exec
INSERT INTO work_queue_draft_mutations(item_id,project_id,revision,action,actor_session_id,created_at)
VALUES (?,?,?,?,?,?);

-- name: WorkQueueItemIsRetired :one
SELECT EXISTS(SELECT 1 FROM work_queue_retired_items WHERE id=?);

-- name: WorkQueueFollowupLane :one
-- Keep the original lane's pause/occupancy barrier until that lane is removed.
SELECT l.id FROM work_queue_lanes l JOIN work_queue_items i ON i.project_id=l.project_id
WHERE i.id=? AND l.completed=FALSE AND l.paused=FALSE
 AND (l.id=i.original_lane_id OR NOT EXISTS(SELECT 1 FROM work_queue_lanes original WHERE original.id=i.original_lane_id AND original.project_id=i.project_id AND original.completed=FALSE))
 AND NOT EXISTS(SELECT 1 FROM work_queue_items active WHERE active.lane_id=l.id AND active.state='in_progress')
ORDER BY l.position,l.id LIMIT 1;

-- name: LatestWorkQueueHumanContinuation :one
-- A person must send a new prompt after the interrupted turn ended. Use the
-- immutable message time (queue order can change) and actual provider receipt.
SELECT m.created_at, interrupted.completed_at, r.accepted_at, t.state, t.completed_at AS followup_ended_at
FROM conversation_turns interrupted
JOIN conversations c ON c.id = interrupted.conversation_id
JOIN conversation_messages m ON m.conversation_id = c.id
JOIN conversation_turns t ON t.id = m.turn_id AND t.conversation_id = c.id
JOIN conversation_input_receipts r ON r.turn_id = t.id AND r.provider_turn_id = t.provider_turn_id
WHERE interrupted.id = sqlc.arg(turn_id) AND interrupted.state = 'interrupted'
  AND interrupted.handled_by_session_id = sqlc.arg(lead_id)
  AND interrupted.rolled_back_at IS NULL AND c.current_session_id = sqlc.arg(lead_id)
  AND t.handled_by_session_id = sqlc.arg(lead_id) AND t.id <> interrupted.id
  AND t.branch_id = c.active_branch_id
  AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL
  AND t.state IN ('running', 'completed', 'interrupted')
  AND m.role = 'user'
  AND (m.authored_by_user OR (m.origin = 'human' AND m.sender_session_id = ''))
ORDER BY m.sequence DESC LIMIT 1;
