-- name: ActiveAutomationDraft :one
-- A provider may already be executing its assigned turn while the scheduler
-- is still acknowledging launch. Require the durable turn owner in both states.
SELECT r.id, r.automation_id, v.revision, v.draft_grant, r.retry_context, r.retry_of,
       s.created_at, v.project_id, v.target, r.mark_pending_override, r.released_from, r.event_input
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
-- Only this creator can use the narrow edit at the creation revision.
SELECT sqlc.embed(d), m.created_at AS marked_pending_at, f.created_at AS changed_draft_refused_at
FROM automation_draft_receipts d
LEFT JOIN automation_draft_refusals f ON f.item_id=d.item_id
LEFT JOIN work_queue_draft_mutations m
 ON m.item_id=d.item_id AND m.project_id=d.project_id AND m.actor_session_id=d.session_id
 AND m.revision=1 AND m.action='edit'
WHERE d.run_id=? ORDER BY d.created_at,d.item_id;

-- name: GetAutomationDraftReceipt :one
SELECT sqlc.embed(d), m.created_at AS marked_pending_at
FROM automation_draft_receipts d LEFT JOIN work_queue_draft_mutations m
 ON m.item_id=d.item_id AND m.project_id=d.project_id AND m.actor_session_id=d.session_id
 AND m.revision=1 AND m.action='edit'
WHERE d.item_id=? AND d.session_id=? AND d.project_id=?;

-- name: RecordChangedDraftRefusal :exec
INSERT INTO automation_draft_refusals(item_id, created_at)
SELECT d.item_id, ?
FROM automation_draft_receipts d JOIN work_queue_items i ON i.id=d.item_id AND i.project_id=d.project_id
WHERE d.item_id=? AND d.session_id=? AND d.run_id=? AND i.revision>1 AND i.draft AND i.state='pending'
 AND NOT EXISTS (SELECT 1 FROM work_queue_draft_mutations m
                 WHERE m.item_id=d.item_id AND m.actor_session_id=d.session_id AND m.revision=1)
ON CONFLICT(item_id) DO NOTHING;

-- name: PromoteAutomationDraft :execrows
-- Never rewrite the brief, approved settings, graph or queue intent.
UPDATE work_queue_items SET draft=FALSE, revision=revision+1, updated_at=?
WHERE work_queue_items.id=? AND work_queue_items.project_id=? AND work_queue_items.lane_id=? AND revision=1 AND draft
 AND state='pending' AND phase='pending' AND started_at IS NULL AND completed_at IS NULL
 AND lead_session_id='' AND orchestrator_id='' AND attempt='' AND dispatch_id=''
 AND NOT dispatch_accepted AND NOT cancel_requested AND error='' AND outcome=''
 AND NOT obsolete_agents AND runtime_failures=0 AND root_hold_operation_id='' AND last_task_hold_at IS NULL
 AND resume_generation=0 AND pr_cycle=0 AND followup_failure_revision=0
 AND EXISTS (SELECT 1 FROM automation_draft_receipts d
             WHERE d.item_id=work_queue_items.id AND d.fingerprint=work_queue_items.creation_hash)
 AND NOT EXISTS (SELECT 1 FROM task_cost_holds h WHERE h.task_id=work_queue_items.raised_by_session_id)
 AND task_group_id IS NULL AND NOT parallelisable AND attachments_json='[]'
 AND EXISTS (SELECT 1 FROM project_work_queues q WHERE q.project_id=work_queue_items.project_id)
 AND EXISTS (SELECT 1 FROM work_queue_lanes l WHERE l.id=work_queue_items.lane_id AND l.project_id=work_queue_items.project_id AND NOT l.paused AND NOT l.completed)
 AND NOT EXISTS (SELECT 1 FROM work_queue_pauses p WHERE p.item_id=work_queue_items.id)
 AND NOT EXISTS (SELECT 1 FROM work_queue_dependencies d WHERE d.item_id=work_queue_items.id)
 AND EXISTS (SELECT 1 FROM automation_queue_origins o WHERE o.item_id=work_queue_items.id);
