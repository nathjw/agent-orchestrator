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
INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES(?,?,?,?,?);

-- name: ListWorkQueueLanes :many
SELECT * FROM work_queue_lanes WHERE project_id=? AND completed=FALSE ORDER BY position,id;

-- name: RenameWorkQueueLane :execrows
UPDATE work_queue_lanes SET name=? WHERE id=? AND project_id=? AND completed=FALSE;

-- name: SetWorkQueueLanePaused :execrows
UPDATE work_queue_lanes SET paused=? WHERE id=? AND project_id=? AND completed=FALSE;

-- name: DeleteEmptyWorkQueueLane :execrows
DELETE FROM work_queue_lanes WHERE work_queue_lanes.id=sqlc.arg(id) AND work_queue_lanes.project_id=sqlc.arg(project_id) AND completed=FALSE
AND NOT EXISTS(SELECT 1 FROM work_queue_items WHERE lane_id=sqlc.arg(id))
AND (SELECT COUNT(*) FROM work_queue_lanes WHERE project_id=sqlc.arg(project_id) AND completed=FALSE)>1;

-- name: InsertWorkQueueItem :exec
INSERT INTO work_queue_items(task_group_id,id,project_id,lane_id,position,title,category,draft,prompt,settings_json,attachments_json,creation_hash,raised_by_session_id,raised_by_name,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?);

-- name: GetWorkQueueItem :one
SELECT * FROM work_queue_items WHERE id=?;

-- name: FindWorkQueueItemForSession :one
SELECT i.* FROM work_queue_items i JOIN sessions s ON s.id=sqlc.arg(session_id)
LEFT JOIN sessions p ON p.id=s.task_parent_id
WHERE i.lead_session_id=s.id OR i.lead_session_id=s.task_parent_id
OR COALESCE(p.client_request_id,s.client_request_id)='work:queue-lead-'||i.id LIMIT 1;

-- name: ListProjectWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=?
ORDER BY CASE state WHEN 'in_progress' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END,CASE WHEN state='completed' THEN completed_at END DESC,position,id LIMIT 1001;

-- name: ListActiveAndFailedWorkQueueItems :many
SELECT * FROM work_queue_items
WHERE project_id=? AND (state='in_progress' OR (state='pending' AND error<>'' AND attempt<>'')
 OR (state='completed' AND outcome='completed'
     AND json_extract(settings_json,'$.autoMerge')=TRUE
     AND (error LIKE 'Manual intervention required:%' OR
       (cancel_requested=FALSE AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=work_queue_items.lead_session_id AND pr.pr_state IN ('open','draft'))))))
ORDER BY created_at,id;

-- name: ListActiveWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=? AND state='in_progress' ORDER BY created_at,id;

-- name: ListWorkQueueFollowupOwners :many
-- Correlate ownership to this project's items instead of building the ownership
-- list for every project on each scheduler wake-up.
SELECT * FROM work_queue_items WHERE project_id=?
AND EXISTS (SELECT 1 FROM work_queue_followup_owners owners WHERE owners.item_id=work_queue_items.id)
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
UPDATE work_queue_items SET task_group_id=?,title=?,category=?,draft=?,prompt=?,settings_json=?,attachments_json=?,lane_id=?,position=?,error='',runtime_failures=0,revision=revision+1,updated_at=? WHERE id=? AND project_id=? AND state='pending' AND revision=?;

-- name: DeletePendingWorkQueueItem :execrows
DELETE FROM work_queue_items WHERE id=? AND project_id=? AND state='pending' AND revision=?
AND NOT EXISTS(SELECT 1 FROM work_queue_dependencies d WHERE d.dependency_id=work_queue_items.id);

-- name: ClaimNextWorkQueueItem :one
UPDATE work_queue_items SET state='in_progress',phase='starting',attempt=sqlc.arg(attempt),dispatch_id=sqlc.arg(dispatch_id),dispatch_accepted=FALSE,orchestrator_id='',error='',revision=revision+1,started_at=sqlc.arg(now),updated_at=sqlc.arg(now)
WHERE id=(SELECT i.id FROM work_queue_items i JOIN project_work_queues q ON q.project_id=i.project_id JOIN work_queue_lanes l ON l.id=i.lane_id
WHERE i.project_id=sqlc.arg(project_id) AND q.running=TRUE AND l.paused=FALSE AND i.state='pending' AND i.draft=FALSE AND i.error=''
AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.lane_id=i.lane_id AND a.state='in_progress')
AND i.id=(SELECT h.id FROM work_queue_items h
 WHERE h.lane_id=i.lane_id AND h.state='pending'
 AND NOT EXISTS(SELECT 1 FROM task_groups g WHERE g.id=h.task_group_id AND (g.cost_held OR g.resume_required)) AND h.draft=FALSE
 AND (CAST(sqlc.arg(pr_review_enabled) AS BOOLEAN) OR json_extract(h.settings_json,'$.taskType') IS NOT 'pr_review')
 AND NOT EXISTS(SELECT 1 FROM work_queue_dependencies d JOIN work_queue_items dependency ON dependency.id=d.dependency_id WHERE d.item_id=h.id AND (dependency.state<>'completed' OR dependency.outcome<>'completed')) ORDER BY h.position,h.created_at,h.id LIMIT 1)
AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.project_id=i.project_id AND a.phase='starting')
ORDER BY i.position,i.created_at,i.id LIMIT 1) RETURNING *;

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
 AND state='completed' AND outcome='completed' AND cancel_requested=FALSE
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
SELECT i.* FROM work_queue_items i
JOIN coordination_work_requests w ON w.id = sqlc.arg(request_id)
LEFT JOIN sessions caller ON caller.id = w.caller_session_id
LEFT JOIN sessions target ON target.id = w.target_session_id
WHERE i.dispatch_id = w.id OR w.id = 'queue-lead-' || i.id
 OR caller.id = i.lead_session_id OR target.id = i.lead_session_id
 OR caller.task_parent_id = i.lead_session_id OR target.task_parent_id = i.lead_session_id
 OR caller.client_request_id = 'work:queue-lead-' || i.id
 OR target.client_request_id = 'work:queue-lead-' || i.id
ORDER BY length(i.id) DESC LIMIT 1;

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
 WHERE s.id=sqlc.arg(actor) AND s.project_id=sqlc.arg(project_id)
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
