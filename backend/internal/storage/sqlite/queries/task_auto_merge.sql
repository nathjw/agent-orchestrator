-- name: GetTaskAutoMerge :one
SELECT * FROM task_auto_merge WHERE task_id=?;

-- name: SetTaskAutoMerge :exec
INSERT INTO task_auto_merge(task_id,enabled,state,reason) VALUES(?,?,?,?)
ON CONFLICT(task_id) DO UPDATE SET enabled=excluded.enabled,revision=revision+1,state=excluded.state,reason=excluded.reason;

-- name: ListTaskAutoMerge :many
SELECT * FROM task_auto_merge WHERE enabled=TRUE;

-- name: ObserveTaskAutoMerge :exec
UPDATE task_auto_merge SET state=?,reason=? WHERE task_id=? AND revision=? AND enabled=TRUE;

-- Only unfinished or delivery-unsettled requests can block readiness. Apply
-- the safety bound after removing settled history, which is retained forever.
-- name: ListTaskAutoMergeWork :many
SELECT * FROM coordination_work_requests
WHERE (caller_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id))
 OR target_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id)))
 AND (phase<>'finished' OR outcome='delivery_unknown' OR wake_state IN ('pending','dispatching','delivery_unknown'))
LIMIT 1001;
