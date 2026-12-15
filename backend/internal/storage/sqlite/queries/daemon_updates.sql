-- name: DaemonUpdateSwitchHosts :many
-- Check every host before allowing the daemon to issue a new mobile identity.
SELECT host_id FROM daemon_updates WHERE json_extract(state_json, '$.Phase') = 'switching' LIMIT 2;

-- name: GetDaemonUpdate :one
SELECT state_json FROM daemon_updates WHERE host_id = ?;

-- name: SaveDaemonUpdate :exec
INSERT INTO daemon_updates(host_id, state_json) VALUES (?, ?)
ON CONFLICT(host_id) DO UPDATE SET state_json = excluded.state_json;

-- name: GetDaemonUpdateRequest :one
SELECT fingerprint FROM daemon_update_requests WHERE host_id = ? AND request_id = ?;

-- name: RecordDaemonUpdateRequest :exec
INSERT INTO daemon_update_requests(host_id, request_id, fingerprint) VALUES (?, ?, ?);

-- name: DaemonUpdateBlockers :many
-- Rank within each kind so a large backlog cannot hide a different blocker.
-- Only project identifiers and lifecycle facts, never job or turn payloads.
WITH facts AS (
 SELECT 1 AS priority, 'task-agent' AS kind, id AS record_id, activity_state AS phase,
   id AS sid, '' AS rid, '' AS tid, '' AS item, '' AS pid
 FROM sessions WHERE NOT is_terminated AND task_parent_id IS NOT NULL AND activity_state NOT IN ('idle','exited')
 UNION ALL SELECT 2,'session',id,activity_state,id,'','','','' FROM sessions
 WHERE NOT is_terminated AND task_parent_id IS NULL AND activity_state NOT IN ('idle','exited')
 UNION ALL SELECT 3,'turn',id,state,handled_by_session_id,coalesce(handled_by_review_id,''),id,'',''
 FROM conversation_turns WHERE state IN ('queued','running')
 UNION ALL SELECT 4,'launch',id,provision_state,id,'','','','' FROM sessions
 WHERE NOT is_terminated AND provision_state='provisioning'
 UNION ALL SELECT 5,'terminal-missing',id,'',id,'','','','' FROM sessions
 WHERE NOT is_terminated AND session_mode <> 'chat' AND activity_state <> 'exited' AND runtime_handle_id = ''
 UNION ALL SELECT 6,'terminal-input',i.id,'unfinished',s.id,'','','',''
 FROM task_terminal_inputs i JOIN sessions s ON i.session_id=s.id
 WHERE NOT i.finished AND NOT s.is_terminated AND s.runtime_launch_id=i.runtime_launch_id
 AND s.runtime_handle_id=i.runtime_handle_id AND s.activity_state <> 'exited'
 UNION ALL SELECT 7,'review-run',id,status,session_id,review_id,'','','' FROM review_run WHERE status='running'
 UNION ALL SELECT 8,'reviewer',id,reviewer_activity_state,session_id,id,'','','' FROM review
 WHERE NOT is_archived AND reviewer_activity_state NOT IN ('','idle','exited')
 UNION ALL SELECT 9,'install',target,status,'','','','','' FROM agent_install_jobs WHERE status IN ('running','installing','verifying')
 UNION ALL SELECT 10,'automation',a.id,a.status,coalesce(a.session_id,''),'','','',coalesce(p.project_id,'')
 FROM automation_runs a LEFT JOIN automations p ON p.id=a.automation_id WHERE a.status IN ('spawning','running')
 UNION ALL SELECT 11,'task-operation',id,phase,task_id,'','','','' FROM task_operations WHERE phase NOT IN ('succeeded','failed','cancelled')
 UNION ALL SELECT 12,'interface',id,phase,session_id,'','','','' FROM session_interface_transitions WHERE completed_at IS NULL
 UNION ALL SELECT 13,'account',id,phase,'','','','','' FROM codex_account_switches WHERE phase NOT IN ('completed','failed')
 UNION ALL SELECT 14,'coordination',id,CASE WHEN wake_state='dispatching' THEN 'wake dispatching' ELSE phase END,
   CASE WHEN wake_state='dispatching' OR target_session_id='' THEN caller_session_id ELSE target_session_id END,'',target_turn_id,
   CASE WHEN operation='send' AND caller_session_id=target_session_id AND target_session_id<>'' AND wake_state='unavailable'
    AND (message_metadata_json='' OR CASE WHEN json_valid(message_metadata_json) THEN
      json_extract(message_metadata_json,'$.sourceKind')='queue_notice'
      AND coalesce(json_extract(message_metadata_json,'$.requestId'),'') IN ('',id)
      AND coalesce(json_extract(message_metadata_json,'$.workItemId'),'') IN ('',substr(id,17,length(id)-41)) END)
    AND id GLOB 'queue-attention-?*-*' AND substr(id,-25,1)='-' AND substr(id,-24) NOT GLOB '*[^0-9a-fA-F]*'
    THEN substr(id,17,length(id)-41) ELSE '' END,''
 FROM coordination_work_requests WHERE phase IN ('dispatching','running') OR wake_state='dispatching'
 UNION ALL SELECT 15,'queue',id,phase,coalesce(nullif(lead_session_id,''),orchestrator_id,''),'','',id,project_id
 FROM work_queue_items WHERE phase IN ('starting','running','stopping')
), ranked AS (
 SELECT *, row_number() OVER (PARTITION BY kind, item <> '' ORDER BY record_id) AS position,
 count(*) OVER (PARTITION BY kind, item <> '') AS total FROM facts
)
SELECT f.kind, CAST(f.record_id AS TEXT) AS record_id, CAST(f.phase AS TEXT) AS phase,
 CAST(f.sid AS TEXT) AS owner_id, CAST(coalesce(s.project_id,nullif(f.pid,''),q.project_id,'') AS TEXT) AS project,
 CAST(coalesce(s.activity_state,'') AS TEXT) AS activity, CAST(coalesce(s.is_terminated,0) AS INTEGER) AS terminated,
 CAST(coalesce(w.lifecycle,'') AS TEXT) AS lifecycle, f.rid, CAST(coalesce(r.reviewer_activity_state,'') AS TEXT) AS reviewer,
 CAST(coalesce(r.harness,s.harness,'') AS TEXT) AS agent, f.tid, CAST(coalesce(t.state,'') AS TEXT) AS turn_state,
 f.item, CAST(coalesce(nullif(q.outcome,''),q.phase,'') AS TEXT) AS item_state,
 CAST(CASE WHEN f.position=100 THEN f.total-100 ELSE 0 END AS INTEGER) AS omitted
FROM ranked f LEFT JOIN sessions s ON s.id=f.sid LEFT JOIN task_workflows w ON w.task_id=s.id
 LEFT JOIN review r ON r.id=f.rid LEFT JOIN conversation_turns t ON t.id=f.tid
 LEFT JOIN work_queue_items q ON q.id=f.item
WHERE f.position<=100 ORDER BY f.priority,f.record_id;

-- name: DaemonUpdateTerminals :many
WITH panes AS (
SELECT handle_id, 0 AS missing, coalesce(project_id,'') AS project, coalesce(session_id,'') AS sid, '' AS rid, '' AS agent FROM shell_terminals
UNION SELECT runtime_handle_id, 0, coalesce(project_id,''), id, '', harness FROM sessions WHERE NOT is_terminated AND runtime_handle_id <> ''
 AND session_mode <> 'chat' AND (runtime_launch_id = '' OR runtime_released_launch_id <> runtime_launch_id)
UNION SELECT reviewer_handle_id, 0, project_id, session_id, id, harness FROM review WHERE interface_mode = 'tui' AND reviewer_handle_id <> ''
-- A legacy handle clear can leave an idle pane outside the normal inventory.
-- Probe the stable reviewer pane until its absence has been established.
UNION SELECT 'review-' || CASE WHEN slot = '' THEN session_id ELSE id END, 1, project_id, session_id, id, harness FROM review
 WHERE NOT is_archived AND interface_mode = 'tui' AND reviewer_handle_id = ''
 AND reviewer_activity_state <> 'exited'
)
SELECT p.handle_id,p.missing,CAST(coalesce(nullif(p.project,''),s.project_id,'') AS TEXT) AS project,
 p.sid,p.rid,CAST(coalesce(nullif(p.agent,''),s.harness,'') AS TEXT) AS agent,
 CAST(coalesce(s.activity_state,'') AS TEXT) AS activity, CAST(coalesce(s.is_terminated,0) AS INTEGER) AS terminated,
 CAST(coalesce(w.lifecycle,'') AS TEXT) AS lifecycle,CAST(coalesce(r.reviewer_activity_state,'') AS TEXT) AS reviewer
FROM panes p LEFT JOIN sessions s ON s.id=p.sid LEFT JOIN task_workflows w ON w.task_id=s.id
 LEFT JOIN review r ON r.id=p.rid;

-- name: DaemonUpdateChatOwners :many
SELECT s.id AS sid, coalesce(s.project_id,'') AS project, s.harness, s.activity_state, s.is_terminated,
 coalesce(w.lifecycle,'') AS lifecycle, '' AS rid, '' AS reviewer FROM sessions s
 LEFT JOIN task_workflows w ON w.task_id=s.id WHERE NOT s.is_terminated AND s.session_mode = 'chat'
 AND s.hibernated_at IS NULL AND s.activity_state <> 'exited'
UNION ALL SELECT r.session_id,r.project_id,r.harness,s.activity_state,s.is_terminated,coalesce(w.lifecycle,''),r.id,r.reviewer_activity_state
 FROM review r JOIN sessions s ON s.id=r.session_id LEFT JOIN task_workflows w ON w.task_id=s.id
 WHERE NOT r.is_archived AND r.interface_mode = 'chat'
 AND (r.controller_generation <> '' OR (r.provider_conversation_id <> '' AND r.reviewer_activity_state <> 'exited'));
