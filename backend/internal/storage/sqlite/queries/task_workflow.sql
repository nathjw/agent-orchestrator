-- name: GetTaskWorkflow :one
SELECT * FROM task_workflows WHERE task_id = (
 SELECT COALESCE(task_parent_id,id) FROM sessions WHERE id = sqlc.arg(session_id)
);

-- name: GetTaskOperation :one
SELECT * FROM task_operations WHERE id = ?;

-- name: GetTaskOperationByRequest :one
SELECT * FROM task_operations WHERE request_id = ?;

-- name: GetActiveTaskOperation :one
SELECT * FROM task_operations WHERE task_id = ? AND phase NOT IN ('succeeded','failed','cancelled');

-- name: ListActiveTaskOperations :many
SELECT * FROM task_operations WHERE phase NOT IN ('succeeded','failed','cancelled') ORDER BY created_at,id;

-- name: InsertTaskOperation :one
INSERT INTO task_operations(id,task_id,request_id,request_hash,command,phase,epoch,reason,created_at,updated_at)
VALUES(?,?,?,?,?,'requested',?,?,?,?) RETURNING *;

-- name: AdvanceTaskOperation :one
UPDATE task_operations SET phase = sqlc.arg(phase), error = sqlc.arg(error),
 revision = revision+1,updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(expected_revision)
RETURNING *;

-- name: UpdateTaskWorkflow :one
UPDATE task_workflows SET lifecycle=sqlc.arg(lifecycle),previous_lifecycle=sqlc.arg(previous_lifecycle),
 epoch=sqlc.arg(epoch),revision=revision+1,completion_reason=sqlc.arg(completion_reason),
 completed_at=sqlc.narg(completed_at),delivery_after=sqlc.narg(delivery_after),updated_at=sqlc.arg(updated_at)
WHERE task_id=sqlc.arg(task_id) AND revision=sqlc.arg(expected_revision)
RETURNING *;

-- name: SnapshotTaskOperationMembers :exec
INSERT INTO task_operation_members(operation_id,session_id,runtime_launch_id,controller_generation)
SELECT sqlc.arg(operation_id),id,runtime_launch_id,controller_generation FROM sessions
WHERE id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id);

-- name: ListTaskOperationMembers :many
SELECT * FROM task_operation_members WHERE operation_id = ? ORDER BY session_id;

-- name: ConfirmTaskOperationMemberStopped :execrows
UPDATE task_operation_members SET stopped = 1
WHERE operation_id = sqlc.arg(operation_id) AND session_id = sqlc.arg(session_id)
 AND task_operation_members.runtime_launch_id = sqlc.arg(runtime_launch_id)
 AND task_operation_members.controller_generation = sqlc.arg(controller_generation)
 AND EXISTS(SELECT 1 FROM sessions WHERE sessions.id=task_operation_members.session_id
   AND sessions.runtime_launch_id=task_operation_members.runtime_launch_id
   AND sessions.controller_generation=task_operation_members.controller_generation
   AND sessions.activity_state='exited' AND sessions.task_agent_stop_pending=0);

-- name: TaskOperationMembersStopped :one
SELECT NOT EXISTS (
 SELECT 1 FROM sessions s LEFT JOIN task_operation_members m
 ON m.session_id=s.id AND m.operation_id=sqlc.arg(operation_id)
 WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND (m.session_id IS NULL OR m.stopped=0 OR m.runtime_launch_id<>s.runtime_launch_id
  OR m.controller_generation<>s.controller_generation OR s.activity_state<>'exited'
  OR s.task_agent_stop_pending<>0)
) AND EXISTS(SELECT 1 FROM task_operation_members WHERE operation_id=sqlc.arg(operation_id)) AS stopped;

-- name: TaskHasUnsettledWork :one
WITH members AS (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id)),
owned_reviews AS (SELECT id FROM review WHERE session_id IN members),
owned_conversations AS (SELECT conversations.id FROM conversations WHERE conversations.current_session_id IN members OR current_review_id IN owned_reviews)
SELECT EXISTS(SELECT 1 FROM conversation_turns WHERE (handled_by_session_id IN members OR handled_by_review_id IN owned_reviews) AND state IN ('queued','running'))
 OR EXISTS(SELECT 1 FROM conversation_edit_deliveries WHERE conversation_id IN owned_conversations AND state='reserved')
 OR EXISTS(SELECT 1 FROM conversation_steer_deliveries WHERE conversation_id IN owned_conversations AND state='reserved')
 OR EXISTS(SELECT 1 FROM review_run WHERE session_id IN members AND status='running')
 OR EXISTS(SELECT 1 FROM review_requests WHERE task_id IN members AND state='pending' AND NOT EXISTS(SELECT 1 FROM review_run WHERE review_run.id=review_requests.id))
 OR EXISTS(SELECT 1 FROM cooperative_pauses WHERE target_session_id IN members AND state IN ('requested','acknowledged','paused','resuming'))
 OR EXISTS(SELECT 1 FROM coordination_work_requests WHERE
  (target_session_id IN members AND phase<>'finished') OR
  (caller_session_id IN members AND wake_suppressed=0 AND (wake_state IN ('pending','dispatching','delivery_unknown')
   -- A checkpoint delivery can create a failure callback while stopping.
   OR (phase<>'finished' AND wake_state='unavailable'
    AND COALESCE(json_extract(payload_json, '$.pauseId'), '')<>''
    AND COALESCE(json_extract(payload_json, '$.pauseStage'), '')<>'ready'))))
 OR EXISTS(SELECT 1 FROM session_interface_transitions WHERE session_id IN members AND phase NOT IN ('completed','failed','cancelled'))
 AS unsettled;

-- name: ListTaskDeliveryPRs :many
SELECT pr.is_merged,pr.is_closed,pr.merged_at_provider,pr.state_changed_at FROM pr
WHERE pr.session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id));

-- name: ProjectTaskLifecycleToSession :exec
UPDATE sessions SET is_terminated=sqlc.arg(archived),activity_state='exited',updated_at=sqlc.arg(updated_at),
 cleanup_generation=cleanup_generation+sqlc.arg(advance_generation)
WHERE sessions.id=sqlc.arg(task_id) AND (is_terminated<>sqlc.arg(archived) OR activity_state<>'exited' OR sqlc.arg(advance_generation)<>0);

-- name: WorkflowCompletionCandidate :one
SELECT EXISTS(SELECT 1 FROM task_workflows t JOIN sessions s ON s.id=t.task_id
WHERE t.task_id=sqlc.arg(task_id) AND t.lifecycle='open' AND s.is_task_preparation=0 AND s.is_terminated=0 AND s.task_type='implementation'
AND NOT EXISTS(SELECT 1 FROM task_operations o WHERE o.task_id=t.task_id AND o.phase NOT IN ('succeeded','failed','cancelled'))
AND NOT EXISTS(SELECT 1 FROM sessions m WHERE (m.id=t.task_id OR m.task_parent_id=t.task_id)
 AND (m.activity_state NOT IN ('idle','exited') OR m.task_agent_stop_pending=1))
AND EXISTS(SELECT 1 FROM pr p JOIN sessions m ON m.id=p.session_id WHERE (m.id=t.task_id OR m.task_parent_id=t.task_id) AND p.is_merged=1)
AND NOT EXISTS(SELECT 1 FROM pr p JOIN sessions m ON m.id=p.session_id WHERE (m.id=t.task_id OR m.task_parent_id=t.task_id) AND p.is_merged=0 AND p.is_closed=0)
);

-- name: CancelStoppedTaskPauses :exec
UPDATE cooperative_pauses SET state='cancelled',updated_at=sqlc.arg(now)
WHERE target_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id))
 AND state NOT IN ('resumed','cancelled');

-- name: ListStoppedTaskUnboundSpawns :many
SELECT w.id AS request_id, s.id AS session_id, s.session_mode AS mode
FROM coordination_work_requests w JOIN sessions s ON s.client_request_id='work:'||w.id
 AND s.client_request_hash=w.request_hash
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND w.operation='spawn' AND w.phase='pending' AND w.target_session_id='';

-- name: SettleStoppedTaskCoordination :exec
UPDATE coordination_work_requests SET phase='finished',outcome='interrupted',error_message='Task stopped',completed_at=sqlc.arg(now),updated_at=sqlc.arg(now)
WHERE target_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id)) AND phase<>'finished';

-- name: SuppressStoppedTaskCallbacks :exec
UPDATE coordination_work_requests SET wake_suppressed=1,wake_state='unavailable',wake_error='Task stopped',updated_at=sqlc.arg(now)
WHERE caller_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id))
 AND wake_suppressed=0 AND (wake_state IN ('pending','dispatching','delivery_unknown')
  OR (phase<>'finished' AND wake_state='unavailable'
   AND COALESCE(json_extract(payload_json, '$.pauseId'), '')<>''
   AND COALESCE(json_extract(payload_json, '$.pauseStage'), '')<>'ready'));

-- name: RejectStoppedTaskEdits :exec
UPDATE conversation_edit_deliveries SET state='rejected',rejection_kind='task_stopped',rejection_message='Task stopped',settled_at=sqlc.arg(now)
WHERE state='reserved' AND conversation_id IN (SELECT conversations.id FROM conversations WHERE conversations.current_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id)));

-- name: RejectStoppedTaskSteers :exec
UPDATE conversation_steer_deliveries SET state='rejected',rejection_kind='task_stopped',rejection_message='Task stopped',settled_at=sqlc.arg(now)
WHERE state='reserved' AND conversation_id IN (SELECT conversations.id FROM conversations WHERE conversations.current_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id)));

-- name: TaskGenerationStopConfirmed :one
SELECT EXISTS (
 SELECT 1 FROM task_operation_members m JOIN task_operations o ON o.id=m.operation_id
 JOIN sessions s ON s.id=m.session_id
 WHERE s.id=sqlc.arg(session_id) AND m.stopped=1
 AND o.phase NOT IN ('succeeded','failed','cancelled')
 AND m.runtime_launch_id=s.runtime_launch_id AND m.controller_generation=s.controller_generation
) AS stopped;

-- name: RecordWorkQueueTaskHold :exec
UPDATE work_queue_items SET revision=revision+1,updated_at=sqlc.arg(now),last_task_hold_at=sqlc.arg(now),
 root_hold_operation_id=CASE WHEN root_hold_operation_id='' AND EXISTS(
  SELECT 1 FROM coordination_work_requests w WHERE w.id='queue-lead-'||work_queue_items.id AND w.phase<>'finished'
 ) THEN sqlc.arg(operation_id) ELSE root_hold_operation_id END
WHERE (state='in_progress' OR id IN (SELECT item_id FROM work_queue_followup_owners))
AND (lead_session_id=sqlc.arg(task_id) OR EXISTS(
 SELECT 1 FROM sessions s WHERE s.id=sqlc.arg(task_id) AND s.client_request_id='work:queue-lead-'||work_queue_items.id
));

-- name: FenceWorkQueueTaskHold :exec
UPDATE work_queue_items SET revision=revision+1,updated_at=sqlc.arg(now)
WHERE (state='in_progress' OR id IN (SELECT item_id FROM work_queue_followup_owners))
AND (lead_session_id=sqlc.arg(task_id) OR EXISTS(
 SELECT 1 FROM sessions s WHERE s.id=sqlc.arg(task_id) AND s.client_request_id='work:queue-lead-'||work_queue_items.id
));

-- name: TaskHoldOwnsCoordinationWork :one
SELECT EXISTS(
 SELECT 1 FROM coordination_work_requests w
 JOIN sessions target ON target.id=w.target_session_id
 JOIN task_operations op ON op.task_id=COALESCE(target.task_parent_id,target.id)
 WHERE w.id=sqlc.arg(request_id) AND op.command='hold'
 AND op.phase NOT IN ('succeeded','failed','cancelled')
) AS held;

-- name: ListLatestTaskHoldMembers :many
SELECT m.* FROM task_operation_members m
WHERE m.operation_id=(SELECT op.id FROM task_operations op
 WHERE op.task_id=sqlc.arg(task_id) AND op.command='hold' AND op.phase='succeeded'
 AND EXISTS(SELECT 1 FROM task_operation_members stopped WHERE stopped.operation_id=op.id AND stopped.stopped=1)
 ORDER BY op.created_at DESC,op.id DESC LIMIT 1) AND m.stopped=1
ORDER BY m.session_id;

-- name: TaskMembersBusyForWorkflowChange :one
SELECT EXISTS (
 SELECT 1 FROM sessions WHERE (id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id))
 AND (is_task_preparation OR provision_state='provisioning' OR activity_state NOT IN ('idle','waiting_input','exited')
  OR task_agent_stop_pending OR task_agent_locked)
);

-- name: SwitchPlanningTaskToImplementation :exec
UPDATE sessions SET task_type='implementation', requested_output='',
 auto_review_enabled=0, auto_inject_ci=0, auto_inject_review=0, updated_at=sqlc.arg(now)
WHERE id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id);

-- name: RecordTaskCompletion :exec
INSERT INTO task_completion_events(scope,task_id,epoch,task_type,reason,automation_origin,completed_at)
SELECT COALESCE(s.project_id,'__standalone__'), t.task_id, t.epoch, s.task_type, t.completion_reason,
    s.automation_invocation OR s.automation_run_id IS NOT NULL OR s.automation_launch_completed
        OR EXISTS (SELECT 1 FROM automation_session_origins o WHERE o.session_id=s.id),
    t.completed_at
FROM task_workflows t JOIN sessions s ON s.id=t.task_id
WHERE t.task_id=? AND t.lifecycle='completed' AND s.kind='worker' AND s.task_parent_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM work_queue_items i WHERE i.lead_session_id=s.id AND i.cancel_requested)
ON CONFLICT(task_id,epoch) DO NOTHING;

-- name: TaskCompletionHead :one
SELECT CAST(COALESCE(MAX(sequence),0) AS INTEGER) FROM task_completion_events WHERE scope=?;

-- name: TaskCompletionEvents :many
SELECT * FROM task_completion_events WHERE scope=? AND sequence>? ORDER BY sequence LIMIT ?;
