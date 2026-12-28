-- name: GetTaskAutoMerge :one
SELECT * FROM task_auto_merge WHERE task_id=?;

-- name: SetTaskAutoMerge :exec
INSERT INTO task_auto_merge(task_id,enabled,state,reason) VALUES(?,?,?,?)
ON CONFLICT(task_id) DO UPDATE SET enabled=excluded.enabled,revision=revision+1,state=excluded.state,reason=excluded.reason;

-- name: DirectTaskAutoMerge :one
-- Keep status separate from consent. A later attached PR reopens the wait.
SELECT sqlc.embed(task_auto_merge),
       EXISTS(SELECT 1 FROM pr WHERE session_id=task_auto_merge.task_id AND is_merged=1)
       AND NOT EXISTS(SELECT 1 FROM pr WHERE session_id=task_auto_merge.task_id AND is_merged=0) AS all_merged
FROM task_auto_merge WHERE task_id=?;

-- Only unfinished or delivery-unsettled requests can block readiness. Apply
-- the safety bound after removing settled history, which is retained forever.
-- A finished request's pending callback to a retired child is parked, not live
-- task work. Keep its receipt unchanged; restoration makes it relevant again.
-- Never ignore unfinished/uncertain work, an in-flight callback, or a caller
-- with a lock or unconfirmed stop. Match the caller even when its target is the lead.
-- name: ListTaskAutoMergeWork :many
SELECT * FROM coordination_work_requests
WHERE (caller_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id))
 OR target_session_id IN (SELECT sessions.id FROM sessions WHERE sessions.id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id)))
 AND (phase<>'finished' OR outcome='delivery_unknown' OR wake_state IN ('pending','dispatching','delivery_unknown'))
 AND NOT (phase='finished' AND outcome<>'delivery_unknown' AND wake_state='pending'
   AND EXISTS (
     SELECT 1 FROM sessions caller
     WHERE caller.id=coordination_work_requests.caller_session_id
       AND caller.task_parent_id=sqlc.arg(task_id)
       AND (caller.task_agent_archived=TRUE OR caller.is_terminated=TRUE)
       AND caller.task_agent_locked=FALSE AND caller.task_agent_stop_pending=FALSE
   ))
LIMIT 1001;
