-- name: GetReviewTarget :one
SELECT * FROM review_targets WHERE task_id = ?;
-- name: InsertReviewTarget :exec
INSERT INTO review_targets(task_id,project_id,pr_url,provider,host,repo,number,snapshot_json,updated_at) VALUES(?,?,?,?,?,?,?,?,?);
-- name: UpdateReviewTargetSnapshot :exec
UPDATE review_targets SET snapshot_json=?,updated_at=? WHERE task_id=?;
-- name: InsertReviewRequest :exec
INSERT INTO review_requests(id,task_id,request_id,target_sha,snapshot_json,publish,created_at,brief) VALUES(?,?,?,?,?,?,?,?);
-- name: GetReviewRequestByKey :one
SELECT * FROM review_requests WHERE task_id=? AND request_id=?;
-- name: GetReviewRequest :one
SELECT * FROM review_requests WHERE id=?;
-- name: ListReviewRequests :many
SELECT * FROM review_requests WHERE task_id=? ORDER BY created_at DESC, id DESC;
-- name: ListPendingReviewRequests :many
SELECT review_requests.* FROM review_requests
WHERE state='pending' AND NOT EXISTS(SELECT 1 FROM review_run WHERE review_run.id=review_requests.id);
-- name: FailReviewRequest :exec
UPDATE review_requests SET state=?,error=? WHERE review_requests.id=? AND state='pending' AND NOT EXISTS(SELECT 1 FROM review_run WHERE review_run.id=review_requests.id);

-- name: ReviewRequestHeld :one
SELECT EXISTS(SELECT 1 FROM task_cost_holds WHERE task_id=sqlc.arg(task_id))
 OR EXISTS(SELECT 1 FROM sessions s WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND (task_agent_locked=1 OR task_agent_stop_pending=1))
 OR EXISTS(SELECT 1 FROM cooperative_pauses WHERE target_session_id=sqlc.arg(task_id) AND state IN ('requested','acknowledged','paused','resuming'))
 OR EXISTS(SELECT 1 FROM work_queue_items w JOIN project_work_queues p ON p.project_id=w.project_id
 WHERE w.lead_session_id=sqlc.arg(task_id) AND (w.cancel_requested=1
  OR ((w.state='in_progress' OR (w.outcome='completed' AND json_extract(w.settings_json,'$.autoMerge')=1))
   AND (w.phase IN ('stopping','paused') OR p.running=0
    OR COALESCE((SELECT json_extract(pause.snapshot_json,'$.stopped') FROM work_queue_pauses pause
      WHERE pause.item_id=w.id ORDER BY pause.generation DESC LIMIT 1),0)=1)))) AS held;

-- name: RecordReviewPublication :exec
UPDATE review_requests SET publication_id=?,publication_error=? WHERE review_requests.id=?
AND EXISTS(SELECT 1 FROM review_run WHERE review_run.id=review_requests.id AND review_run.status='running');

-- name: ListOpenReviewTargets :many
SELECT r.* FROM review_targets r JOIN task_workflows t ON t.task_id=r.task_id
JOIN sessions s ON s.id=r.task_id
WHERE s.task_type='pr_review' AND s.is_terminated=0 AND (t.lifecycle='open' OR (t.lifecycle='completed' AND t.completion_reason='review_merged'));

-- name: UpdateTaskReviewArchivePreference :exec
UPDATE task_workflows SET review_auto_archive_on_merge=?,revision=revision+1,updated_at=? WHERE task_id=?;

-- name: ReviewSettlementHeld :one
SELECT EXISTS(SELECT 1 FROM sessions WHERE (id=sqlc.arg(task_id) OR task_parent_id=sqlc.arg(task_id))
 AND (task_agent_stop_pending=1 OR task_agent_locked=1 OR
 (is_terminated=0 AND task_agent_archived=0 AND activity_state IN ('active','blocked','waiting_input'))))
 OR EXISTS(SELECT 1 FROM task_cost_holds WHERE task_id=sqlc.arg(task_id)) AS held;

-- name: ReviewArchiveStopped :one
SELECT EXISTS(SELECT 1 FROM sessions s WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND s.is_terminated=0 AND s.task_agent_archived=0 AND s.activity_state='exited') AS stopped;

-- name: ListReviewLiveMembers :many
SELECT sessions.id FROM sessions WHERE (sessions.id=sqlc.arg(task_id) OR sessions.task_parent_id=sqlc.arg(task_id))
 AND sessions.is_terminated=0 AND sessions.task_agent_archived=0;
