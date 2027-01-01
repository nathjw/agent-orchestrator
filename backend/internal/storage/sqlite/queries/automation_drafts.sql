-- name: ActiveAutomationDraft :one
-- A provider may already be executing its assigned turn while the scheduler
-- is still acknowledging launch. Require the durable turn owner in both states.
SELECT r.id, r.automation_id, v.revision, v.draft_grant, r.retry_context, r.retry_of,
       s.created_at, v.project_id, v.target
FROM sessions s
JOIN automation_runs r ON r.id=s.automation_run_id
JOIN automations a ON a.id=r.automation_id AND a.revision=r.revision
JOIN automation_versions v ON v.automation_id=a.id AND v.revision=a.revision
JOIN conversation_turns t ON t.id=r.chat_turn_id AND t.handled_by_session_id=s.id
JOIN conversations c ON c.id=t.conversation_id AND c.current_session_id=s.id AND c.active_branch_id=t.branch_id
JOIN work_queue_lanes l ON l.id=sqlc.arg(lane) AND l.project_id=sqlc.arg(destination)
JOIN projects p ON p.id=l.project_id AND p.archived_at IS NULL
WHERE s.id=sqlc.arg(actor) AND s.automation_invocation AND NOT s.is_terminated
  AND s.kind='worker' AND s.session_mode='chat' AND s.task_parent_id IS NULL
  AND NOT s.task_agent_locked AND NOT s.task_agent_archived AND NOT s.task_agent_stop_pending
  AND t.state='running' AND t.handled_by_review_id IS NULL
  AND r.turn_result='' AND NOT r.stop_requested AND NOT r.held
  AND ((r.status='running' AND r.session_id=s.id)
       OR (r.status='spawning' AND (r.session_id IS NULL OR r.session_id=s.id) AND r.lease_expires_at>sqlc.arg(now)))
  AND a.archived_at IS NULL AND a.enabled AND NOT l.completed
  AND a.draft_grant<>'' AND a.draft_grant=v.draft_grant AND a.target=v.target
  AND COALESCE(s.project_id,'')=v.project_id AND r.worktree_project_id=v.project_id
  AND ((v.target='standalone' AND r.standalone AND v.project_id='')
    OR (v.target='worktree' AND NOT r.standalone AND v.project_id=l.project_id));

-- name: FindAutomationDraft :many
SELECT r.* FROM automation_draft_receipts r
WHERE r.original_run_id=sqlc.arg(original_run_id) AND (
    r.request_id=sqlc.arg(request_id) OR r.fingerprint=sqlc.arg(fingerprint)
    OR r.item_id=(SELECT a.item_id FROM automation_draft_aliases a
                  WHERE a.original_run_id=r.original_run_id AND a.request_id=sqlc.arg(request_id))
);

-- name: BindAutomationDraftAlias :exec
INSERT INTO automation_draft_aliases(original_run_id,request_id,item_id)
VALUES(?,?,?) ON CONFLICT(original_run_id,request_id) DO NOTHING;

-- name: AutomationDraftVolume :one
SELECT (SELECT count(*) FROM automation_draft_receipts d WHERE d.original_run_id=?) AS occurrence,
       (SELECT count(*) FROM automation_draft_receipts d WHERE d.automation_id=? AND d.created_at>=?) AS recent;

-- name: InsertAutomationDraftReceipt :exec
INSERT INTO automation_draft_receipts(host_id, automation_id, revision, original_run_id, run_id,
    session_id, project_id, lane_id, request_id, fingerprint, item_id, created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?);

-- name: ListAutomationDraftReceipts :many
SELECT * FROM automation_draft_receipts WHERE run_id=? ORDER BY created_at,item_id;
