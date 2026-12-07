-- name: InsertPlanningResult :one
INSERT INTO planning_results(id,task_id,request_id,request_hash,epoch,summary,references_json,delivered_at)
VALUES(?,?,?,?,?,?,?,?) RETURNING *;

-- name: ListPlanningResults :many
SELECT * FROM planning_results WHERE task_id=? ORDER BY delivered_at,id;

-- name: GetPlanningResultByRequest :one
SELECT * FROM planning_results WHERE task_id=? AND request_id=?;

-- name: PlanningArtifactReference :one
SELECT a.id,a.path,s.id AS session_id,s.project_id FROM session_artifacts a JOIN sessions s ON s.id=a.session_id
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND s.project_id IS (SELECT project_id FROM sessions WHERE id=sqlc.arg(task_id))
 AND a.session_id=sqlc.arg(session_id) AND ((sqlc.arg(artifact_id)='' AND a.path=sqlc.arg(path)) OR a.id=sqlc.arg(artifact_id)) AND a.registered_at IS NOT NULL;

-- name: PlanningResponseReference :one
SELECT m.id,m.conversation_id,t.id AS turn_id,t.handled_by_session_id AS session_id,s.project_id
FROM conversation_messages m JOIN conversation_turns t ON t.id=m.turn_id JOIN sessions s ON s.id=t.handled_by_session_id
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND s.project_id IS (SELECT project_id FROM sessions WHERE id=sqlc.arg(task_id))
 AND m.id=sqlc.arg(message_id) AND m.role='assistant' AND m.streaming=0 AND length(trim(m.text))>0
 AND t.state='completed' AND t.rolled_back_at IS NULL AND t.handled_by_review_id IS NULL;

-- name: PlanningProposalReference :one
SELECT w.id,w.project_id,w.raised_by_session_id FROM work_queue_items w JOIN sessions s ON s.id=w.raised_by_session_id
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id)) AND w.id=sqlc.arg(item_id)
 AND s.project_id IS (SELECT project_id FROM sessions WHERE id=sqlc.arg(task_id))
 AND w.project_id=s.project_id AND w.draft=1 AND w.state='pending' AND w.lead_session_id='' AND w.attempt='';

-- name: PlanningDeliveryHeld :one
SELECT EXISTS(SELECT 1 FROM sessions s WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
 AND (task_agent_locked=1 OR task_agent_stop_pending=1))
 OR EXISTS(SELECT 1 FROM cooperative_pauses WHERE target_session_id=sqlc.arg(task_id) AND state IN ('requested','acknowledged','paused','resuming'))
 OR EXISTS(SELECT 1 FROM work_queue_items w JOIN project_work_queues p ON p.project_id=w.project_id
 WHERE w.lead_session_id=sqlc.arg(task_id) AND (w.cancel_requested=1
  OR ((w.state='in_progress' OR (w.outcome='completed' AND json_extract(w.settings_json,'$.autoMerge')=1))
   AND (w.phase IN ('stopping','paused') OR p.running=0
    OR COALESCE((SELECT json_extract(pause.snapshot_json,'$.stopped') FROM work_queue_pauses pause
      WHERE pause.item_id=w.id ORDER BY pause.generation DESC LIMIT 1),0)=1)))) AS held;

-- name: InsertResultPresentation :exec
INSERT INTO planning_results(id,task_id,request_id,request_hash,epoch,summary,references_json,delivered_at,presentation_only,turn_id)
VALUES(?,?,?,?,?,?,?,?,1,?);
