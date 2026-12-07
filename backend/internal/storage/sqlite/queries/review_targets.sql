-- name: GetReviewTarget :one
SELECT * FROM review_targets WHERE task_id = ?;
-- name: InsertReviewTarget :exec
INSERT INTO review_targets(task_id,project_id,pr_url,provider,host,repo,number,snapshot_json,updated_at) VALUES(?,?,?,?,?,?,?,?,?);
-- name: UpdateReviewTargetSnapshot :exec
UPDATE review_targets SET snapshot_json=?,updated_at=? WHERE task_id=?;
-- name: InsertReviewRequest :exec
INSERT INTO review_requests(id,task_id,request_id,target_sha,snapshot_json,publish,created_at) VALUES(?,?,?,?,?,?,?);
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
SELECT EXISTS(SELECT 1 FROM sessions s WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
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
