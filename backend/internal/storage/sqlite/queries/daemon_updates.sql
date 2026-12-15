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

-- name: DaemonUpdateBlocker :one
SELECT CASE
 WHEN EXISTS (SELECT 1 FROM sessions WHERE NOT is_terminated AND task_parent_id IS NOT NULL
              AND activity_state NOT IN ('idle','exited')) THEN 'Task agent active or waiting'
 WHEN EXISTS (SELECT 1 FROM sessions WHERE NOT is_terminated AND activity_state NOT IN ('idle','exited'))
   OR EXISTS (SELECT 1 FROM conversation_turns WHERE state IN ('queued','running')) THEN 'Agent turn active or pending'
 WHEN EXISTS (SELECT 1 FROM sessions WHERE NOT is_terminated AND provision_state = 'provisioning')
   THEN 'Session launch in progress'
 WHEN EXISTS (SELECT 1 FROM sessions WHERE NOT is_terminated AND session_mode <> 'chat'
              AND activity_state <> 'exited' AND runtime_handle_id = '')
   OR EXISTS (SELECT 1 FROM task_terminal_inputs i JOIN sessions s ON i.session_id=s.id
              WHERE NOT i.finished AND NOT s.is_terminated AND s.runtime_launch_id=i.runtime_launch_id
              AND s.runtime_handle_id=i.runtime_handle_id AND s.activity_state <> 'exited')
   THEN 'Terminal activity unknown'
 WHEN EXISTS (SELECT 1 FROM review_run WHERE status = 'running')
   OR EXISTS (SELECT 1 FROM review WHERE NOT is_archived AND reviewer_activity_state NOT IN ('','idle','exited'))
   THEN 'Review in progress'
 WHEN EXISTS (SELECT 1 FROM agent_install_jobs WHERE status IN ('running','installing','verifying'))
   OR EXISTS (SELECT 1 FROM automation_runs WHERE status IN ('spawning','running'))
   OR EXISTS (SELECT 1 FROM task_operations WHERE phase NOT IN ('succeeded','failed','cancelled'))
   OR EXISTS (SELECT 1 FROM session_interface_transitions WHERE completed_at IS NULL)
   OR EXISTS (SELECT 1 FROM codex_account_switches WHERE phase NOT IN ('completed','failed'))
   OR EXISTS (SELECT 1 FROM coordination_work_requests WHERE phase IN ('dispatching','running') OR wake_state = 'dispatching')
   OR EXISTS (SELECT 1 FROM work_queue_items WHERE phase IN ('starting','running','stopping'))
   THEN 'Job in progress'
 ELSE '' END AS reason;

-- name: DaemonUpdateTerminals :many
SELECT handle_id FROM shell_terminals
UNION SELECT runtime_handle_id FROM sessions WHERE NOT is_terminated AND runtime_handle_id <> ''
 AND session_mode <> 'chat' AND (runtime_launch_id = '' OR runtime_released_launch_id <> runtime_launch_id)
UNION SELECT reviewer_handle_id FROM review WHERE interface_mode = 'tui' AND reviewer_handle_id <> ''
-- A legacy handle clear can leave an idle pane outside the normal inventory.
-- Probe the stable reviewer pane until its absence has been established.
UNION SELECT 'review-' || CASE WHEN slot = '' THEN session_id ELSE id END FROM review
 WHERE NOT is_archived AND interface_mode = 'tui' AND reviewer_handle_id = ''
 AND reviewer_launch_id <> '' AND reviewer_activity_state <> 'exited';

-- name: DaemonUpdateChatOwners :many
SELECT id AS owner FROM sessions WHERE NOT is_terminated AND session_mode = 'chat'
 AND hibernated_at IS NULL AND activity_state <> 'exited'
UNION SELECT 'review-' || id FROM review WHERE NOT is_archived AND interface_mode = 'chat'
 AND (controller_generation <> '' OR (provider_conversation_id <> '' AND reviewer_activity_state <> 'exited'));
