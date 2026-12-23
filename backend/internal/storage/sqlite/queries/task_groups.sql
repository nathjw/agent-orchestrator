-- name: ListTaskGroups :many
SELECT * FROM task_groups WHERE project_id=? AND NOT retired ORDER BY name_key,id;

-- name: GetTaskGroup :one
SELECT * FROM task_groups WHERE project_id=? AND id=? AND NOT retired;

-- name: TaskGroupRequest :one
SELECT * FROM task_groups WHERE project_id=? AND request_id=?;

-- name: CreateTaskGroup :one
INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name)
VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING RETURNING *;

-- name: RenameTaskGroup :one
UPDATE OR IGNORE task_groups SET name=?,name_key=?,revision=revision+1
WHERE project_id=? AND id=? AND revision=? AND NOT retired RETURNING *;

-- name: RetireTaskGroup :execrows
UPDATE task_groups SET retired=TRUE,revision=revision+1
WHERE task_groups.project_id=? AND task_groups.id=? AND task_groups.revision=? AND NOT task_groups.retired
AND NOT EXISTS(SELECT 1 FROM task_group_memberships WHERE group_id=task_groups.id)
AND NOT EXISTS(SELECT 1 FROM work_queue_items WHERE task_group_id=task_groups.id);

-- name: SaveTaskMembership :exec
INSERT INTO task_group_memberships(task_id,group_id,joined_by_seed) VALUES(?,?,?)
ON CONFLICT(task_id) DO UPDATE SET
    group_id=excluded.group_id, joined_by_seed=excluded.joined_by_seed,
    prior_revision=revision, revision=max(revision,rolled_back_revision)+1;

-- name: RelatedTaskJoins :many
SELECT task_id FROM task_group_memberships WHERE joined_by_seed=?;

-- name: RollbackRelatedTaskJoin :exec
UPDATE task_group_memberships
SET group_id=NULL, joined_by_seed=NULL, rolled_back_revision=revision, revision=prior_revision
WHERE joined_by_seed=? AND task_id=?;

-- Membership is unique per root. Queue entries and task policy rows are
-- deliberately absent, including for tasks with no budget or usage yet.
-- name: TaskGroupCostRoots :many
SELECT g.id AS group_id, s.id AS task_id, s.display_name, s.is_terminated, CAST(EXISTS(SELECT 1 FROM task_group_stops WHERE task_id=s.id AND pending) AS INTEGER) AS pending
FROM task_groups g
JOIN task_group_memberships m ON m.group_id=g.id
JOIN sessions s ON s.id=m.task_id AND s.project_id=g.project_id
WHERE g.project_id=sqlc.arg(project_id) AND NOT g.retired
 AND (sqlc.arg(group_id)='' OR g.id=sqlc.arg(group_id))
 AND s.kind='worker' AND s.task_parent_id IS NULL
ORDER BY g.id,s.id;

-- Charges from removed members contribute to the budget without creating
-- a synthetic task or changing the reported member count.
-- name: GroupBudgetCharges :many
SELECT g.id AS group_id,c.amount
FROM task_groups g JOIN budget_charges c ON c.group_id=g.id
LEFT JOIN harness_cost_settings h ON h.harness=c.harness
WHERE g.project_id=sqlc.arg(project_id) AND NOT g.retired
 AND (sqlc.arg(group_id)='' OR g.id=sqlc.arg(group_id))
 AND COALESCE(h.counts_towards_limit,TRUE);

-- name: SetGroupLimit :execrows
UPDATE task_groups SET max_cost_usd=?,revision=revision+1
WHERE project_id=? AND id=? AND revision=? AND NOT retired;

-- name: BreachGroup :exec
UPDATE task_groups SET cost_held=TRUE, breach_id=?,revision=revision+1
WHERE id=? AND NOT cost_held;

-- name: RequestGroupStops :exec
INSERT INTO task_group_stops(task_id,group_id,breach_id)
 SELECT m.task_id,g.id,g.breach_id FROM task_group_memberships m
 JOIN task_groups g ON g.id=m.group_id WHERE g.id=? AND g.cost_held
 ON CONFLICT(task_id) DO UPDATE SET pending=TRUE,breach_id=excluded.breach_id
 WHERE task_group_stops.breach_id<>excluded.breach_id;

-- name: ReleaseGroupLimit :exec
UPDATE task_groups SET cost_held=FALSE,revision=revision+1,
 resume_required=EXISTS(SELECT 1 FROM task_group_stops WHERE group_id=task_groups.id)
 OR EXISTS(SELECT 1 FROM work_queue_items WHERE task_group_id=task_groups.id AND state='in_progress')
WHERE task_groups.id=? AND cost_held AND NOT EXISTS(SELECT 1 FROM task_group_stops WHERE group_id=task_groups.id AND pending);

-- name: ResumeGroup :execrows
UPDATE task_groups SET resume_required=FALSE,revision=revision+1
WHERE project_id=? AND id=? AND revision=? AND NOT cost_held AND resume_required;

-- name: ClearGroupStops :exec
DELETE FROM task_group_stops WHERE group_id=sqlc.arg(group_id) AND pending=FALSE;

-- name: ConfirmGroupStop :exec
UPDATE task_group_stops SET pending=FALSE WHERE task_id=? AND breach_id=? AND pending;

-- name: PendingGroupStop :one
SELECT CAST(COALESCE((SELECT breach_id FROM task_group_stops WHERE task_id=? AND pending),'') AS TEXT);

-- name: ListGroupStops :many
SELECT * FROM task_group_stops WHERE pending;

-- name: ListBudgetGroups :many
SELECT * FROM task_groups WHERE NOT retired AND (max_cost_usd IS NOT NULL OR cost_held);

-- name: ListGroupNotices :many
SELECT * FROM task_groups g WHERE g.cost_held AND NOT EXISTS
 (SELECT 1 FROM notifications n WHERE n.source_key='group-cost:'||g.breach_id);

-- name: GroupNoticeCurrent :one
SELECT EXISTS(SELECT 1 FROM task_groups WHERE cost_held AND 'group-cost:'||breach_id=CAST(sqlc.arg(source_key) AS TEXT));

-- name: GroupBlocked :one
SELECT EXISTS(SELECT 1 FROM task_groups WHERE id=? AND (cost_held OR resume_required));

-- name: TaskCostBlocked :one
SELECT EXISTS(SELECT 1 FROM task_cost_holds WHERE task_id=(SELECT COALESCE(task_parent_id,id) FROM sessions WHERE id=?));

-- name: BudgetGroupForOwner :one
SELECT g.* FROM task_groups g JOIN task_group_memberships m ON g.id=m.group_id
JOIN sessions s ON m.task_id=COALESCE(s.task_parent_id,s.id)
WHERE g.max_cost_usd IS NOT NULL AND s.id=CASE WHEN CAST(sqlc.arg(owner_kind) AS TEXT)='review'
 THEN (SELECT session_id FROM review WHERE review.id=CAST(sqlc.arg(owner_id) AS TEXT)) ELSE CAST(sqlc.arg(owner_id) AS TEXT) END;

-- name: ReviewUsageOwner :one
SELECT review_id FROM review_usage_bindings WHERE id=?;

-- name: GroupForTask :one
SELECT g.* FROM task_groups g JOIN task_group_memberships m ON m.group_id=g.id
JOIN sessions s ON m.task_id=COALESCE(s.task_parent_id,s.id) WHERE s.id=?;

-- name: QueueBudgetBlocked :one
-- Between spawn and binding the stable request ID already identifies the
-- actual lead. Its current membership supersedes the original assignment.
SELECT EXISTS(SELECT 1 FROM work_queue_items i
 LEFT JOIN sessions unbound ON i.lead_session_id='' AND unbound.client_request_id='work:queue-lead-'||i.id
 WHERE i.id=? AND CASE
 WHEN i.lead_session_id<>'' OR unbound.id IS NOT NULL THEN EXISTS(
   SELECT 1 FROM task_cost_holds WHERE task_id=COALESCE(NULLIF(i.lead_session_id,''),unbound.id))
 ELSE EXISTS(SELECT 1 FROM task_groups g WHERE g.id=i.task_group_id AND (g.cost_held OR g.resume_required)) END);

-- Free the project's single startup slot without releasing the lane, attempt
-- or stable request identity. Admission is rechecked on explicit resumption.
-- name: ParkGroupStarts :exec
UPDATE work_queue_items SET phase='paused',revision=revision+1,last_task_hold_at=sqlc.arg(now)
WHERE phase='starting' AND NOT cancel_requested AND
 COALESCE((SELECT COALESCE(m.group_id,'') FROM sessions s LEFT JOIN task_group_memberships m ON s.id=m.task_id
 WHERE s.client_request_id='work:queue-lead-'||work_queue_items.id),task_group_id)=sqlc.arg(group_id);

-- name: RecordBudgetStoppedAgents :exec
INSERT INTO budget_stopped_agents(session_id,runtime_launch_id,controller_generation,breach_id)
 SELECT id,runtime_launch_id,controller_generation,sqlc.arg(breach_id) FROM sessions
 WHERE id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id)
 ON CONFLICT(session_id) DO UPDATE SET runtime_launch_id=excluded.runtime_launch_id,
 controller_generation=excluded.controller_generation,breach_id=excluded.breach_id;

-- name: CurrentBudgetStoppedAgents :many
SELECT b.* FROM budget_stopped_agents b JOIN sessions s ON s.id=b.session_id
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND s.runtime_launch_id=b.runtime_launch_id AND s.controller_generation=b.controller_generation;
