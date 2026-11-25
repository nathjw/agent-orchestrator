-- name: InsertProjectWorkQueue :exec
INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES(?,?,?) ON CONFLICT DO NOTHING;

-- name: GetProjectWorkQueue :one
SELECT * FROM project_work_queues WHERE project_id=?;

-- name: ListScheduledWorkQueues :many
SELECT * FROM project_work_queues q WHERE running=TRUE OR EXISTS(SELECT 1 FROM work_queue_items i WHERE i.project_id=q.project_id AND i.state='in_progress') ORDER BY q.updated_at,q.project_id LIMIT 1000;

-- name: UpdateProjectWorkQueue :execrows
UPDATE project_work_queues SET running=?,generation=generation+1,revision=revision+1,completion_rule=?,error='',updated_at=? WHERE project_id=? AND revision=?;

-- name: SetProjectWorkQueueError :exec
UPDATE project_work_queues SET error=sqlc.arg(error),revision=revision+1,updated_at=sqlc.arg(updated_at) WHERE project_id=sqlc.arg(project_id) AND error<>sqlc.arg(error);

-- name: InsertWorkQueueLane :exec
INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES(?,?,?,?,?);

-- name: ListWorkQueueLanes :many
SELECT * FROM work_queue_lanes WHERE project_id=? ORDER BY position,id;

-- name: RenameWorkQueueLane :execrows
UPDATE work_queue_lanes SET name=? WHERE id=? AND project_id=?;

-- name: DeleteEmptyWorkQueueLane :execrows
DELETE FROM work_queue_lanes WHERE work_queue_lanes.id=sqlc.arg(id) AND work_queue_lanes.project_id=sqlc.arg(project_id)
AND NOT EXISTS(SELECT 1 FROM work_queue_items WHERE lane_id=sqlc.arg(id))
AND (SELECT COUNT(*) FROM work_queue_lanes WHERE project_id=sqlc.arg(project_id))>1;

-- name: InsertWorkQueueItem :exec
INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?);

-- name: GetWorkQueueItem :one
SELECT * FROM work_queue_items WHERE id=?;

-- name: FindWorkQueueItemForSession :one
SELECT i.* FROM work_queue_items i JOIN sessions s ON s.id=sqlc.arg(session_id)
LEFT JOIN sessions p ON p.id=s.task_parent_id
WHERE i.lead_session_id=s.id OR i.lead_session_id=s.task_parent_id
OR COALESCE(p.client_request_id,s.client_request_id)='work:queue-lead-'||i.id LIMIT 1;

-- name: ListProjectWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=?
ORDER BY CASE state WHEN 'in_progress' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END,CASE WHEN state='completed' THEN -position ELSE position END,id LIMIT 1001;

-- name: ListActiveWorkQueueItems :many
SELECT * FROM work_queue_items WHERE project_id=? AND state='in_progress' ORDER BY created_at,id;

-- name: NextWorkQueueItemPosition :one
SELECT CAST(COALESCE(MAX(position),0)+1024 AS INTEGER) FROM work_queue_items WHERE lane_id=?;

-- name: CountPendingWorkQueueItems :one
SELECT COUNT(*) FROM work_queue_items WHERE project_id=? AND state<>'completed';

-- name: EditPendingWorkQueueItem :execrows
UPDATE work_queue_items SET prompt=?,settings_json=?,lane_id=?,position=?,error='',revision=revision+1,updated_at=? WHERE id=? AND project_id=? AND state='pending' AND revision=?;

-- name: DeletePendingWorkQueueItem :execrows
DELETE FROM work_queue_items WHERE id=? AND project_id=? AND state='pending' AND revision=?;

-- name: ClaimNextWorkQueueItem :one
UPDATE work_queue_items SET state='in_progress',phase='starting',attempt=sqlc.arg(attempt),dispatch_id=sqlc.arg(dispatch_id),dispatch_accepted=FALSE,orchestrator_id='',error='',revision=revision+1,started_at=sqlc.arg(now),updated_at=sqlc.arg(now)
WHERE id=(SELECT i.id FROM work_queue_items i JOIN project_work_queues q ON q.project_id=i.project_id
WHERE i.project_id=sqlc.arg(project_id) AND q.running=TRUE AND i.state='pending' AND i.error=''
AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.lane_id=i.lane_id AND a.state='in_progress')
AND i.id=(SELECT h.id FROM work_queue_items h WHERE h.lane_id=i.lane_id AND h.state='pending' ORDER BY h.position,h.created_at,h.id LIMIT 1)
AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.project_id=i.project_id AND a.phase='starting')
ORDER BY i.position,i.created_at,i.id LIMIT 1) RETURNING *;

-- name: UpdateWorkQueueItemWorkflow :execrows
UPDATE work_queue_items SET state=?,phase=?,outcome=?,error=?,lead_session_id=?,orchestrator_id=?,attempt=?,dispatch_id=?,dispatch_accepted=?,cancel_requested=?,resume_generation=?,revision=revision+1,updated_at=?,started_at=?,completed_at=?
WHERE id=? AND state<>'completed' AND revision=?;

-- name: ListPendingWorkQueueLaneItems :many
SELECT * FROM work_queue_items WHERE lane_id=? AND state='pending' ORDER BY position,created_at,id;

-- name: SetPendingWorkQueueItemPosition :execrows
UPDATE work_queue_items SET lane_id=?,position=?,revision=revision+1,updated_at=? WHERE id=? AND state='pending' AND revision=?;
