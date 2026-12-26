-- name: InsertCoordinationWork :exec
INSERT INTO coordination_work_requests (
    id, request_hash, caller_session_id, operation, payload_json, target_session_id, created_at, updated_at, message_metadata_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO NOTHING;

-- name: GetCoordinationJoinMember :one
SELECT * FROM coordination_join_members WHERE request_id = ?;

-- name: InsertCoordinationJoinMember :exec
INSERT INTO coordination_join_members(request_id, join_request_id, lead_session_id) VALUES (?, ?, ?);

-- name: SetCoordinationJoinMessage :one
UPDATE coordination_work_requests
SET dispatch_message = CASE WHEN dispatch_message = '' THEN sqlc.arg(message) ELSE dispatch_message END
WHERE id = sqlc.arg(id) AND phase IN ('pending','dispatching')
RETURNING dispatch_message;

-- name: GetCoordinationWork :one
SELECT * FROM coordination_work_requests WHERE id = ?;

-- name: ListCoordinationWorkByCaller :many
SELECT * FROM coordination_work_requests WHERE caller_session_id = ?
ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: ListOutstandingCoordinationWork :many
SELECT * FROM coordination_work_requests
WHERE (phase <> 'finished' OR wake_state IN ('pending', 'dispatching'))
AND (blocked_reason=''
 OR (phase IN ('dispatching','running') AND target_mode='chat' AND target_session_id<>'')
 OR (phase='running' AND EXISTS (
    SELECT 1 FROM work_queue_continuations c
    JOIN coordination_work_requests replacement ON replacement.id=c.replacement_request_id
    WHERE c.original_request_id=coordination_work_requests.id AND replacement.phase='finished'
 )))
ORDER BY updated_at, created_at, id LIMIT ?;

-- name: TouchCoordinationWork :exec
UPDATE coordination_work_requests SET updated_at = ? WHERE id = ?;

-- name: SetCoordinationTarget :execrows
UPDATE coordination_work_requests SET target_session_id = sqlc.arg(target_session_id), target_mode = sqlc.arg(target_mode), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND phase = 'pending' AND (target_session_id = '' OR target_session_id = sqlc.arg(target_session_id));

-- name: BeginCoordinationDispatch :execrows
UPDATE coordination_work_requests SET phase = 'dispatching', target_mode = sqlc.arg(target_mode), target_launch_id = sqlc.arg(target_launch_id),
    dispatch_started_at = sqlc.arg(dispatch_started_at), updated_at = sqlc.arg(dispatch_started_at)
WHERE id = sqlc.arg(id) AND phase = 'pending';

-- name: DeferCoordinationDispatch :execrows
UPDATE coordination_work_requests SET phase = 'pending', dispatch_started_at = NULL, updated_at = ?
WHERE id = ? AND phase = 'dispatching' AND accepted_at IS NULL;

-- name: AcceptCoordinationChatTurn :execrows
UPDATE coordination_work_requests SET phase = 'running', target_turn_id = sqlc.arg(target_turn_id),
    accepted_at = COALESCE(accepted_at, sqlc.arg(accepted_at)), updated_at = sqlc.arg(accepted_at)
WHERE id = sqlc.arg(id) AND phase IN ('pending', 'dispatching');

-- name: FinishCoordinationWork :execrows
UPDATE coordination_work_requests SET phase = 'finished', outcome = sqlc.arg(outcome), result_excerpt = sqlc.arg(result_excerpt), error_message = sqlc.arg(error_message),
    completed_at = sqlc.arg(completed_at), updated_at = sqlc.arg(completed_at),
    wake_state = CASE WHEN wake_suppressed = 0 AND wake_state = 'unavailable' AND (sqlc.arg(outcome) = 'failed' OR sqlc.arg(outcome) = 'delivery_unknown')
        AND COALESCE(json_extract(payload_json, '$.pauseId'), '') <> ''
        AND COALESCE(json_extract(payload_json, '$.pauseStage'), '') <> 'ready'
        THEN 'pending' ELSE wake_state END
WHERE id = sqlc.arg(id) AND phase <> 'finished';

-- name: SetCoordinationWakeState :execrows
UPDATE coordination_work_requests SET wake_state = ?, wake_error = ?,
    wake_accepted_at = ?, updated_at = ?
WHERE id = ? AND phase = 'finished' AND wake_state <> 'accepted' AND wake_suppressed = 0;

-- name: BeginCoordinationWake :execrows
UPDATE coordination_work_requests SET wake_state = 'dispatching', wake_error = '', updated_at = ?
WHERE id = ? AND phase = 'finished' AND wake_state = 'pending' AND wake_suppressed = 0;

-- name: RecordCoordinationNativeProtocol :exec
INSERT INTO coordination_native_protocols (session_id, runtime_launch_id, version, observed_at)
VALUES (?, ?, 1, ?)
ON CONFLICT(session_id, runtime_launch_id) DO UPDATE SET observed_at = excluded.observed_at;

-- name: CoordinationNativeProtocol :one
SELECT EXISTS(SELECT 1 FROM coordination_native_protocols WHERE session_id = ? AND runtime_launch_id = ?);

-- name: AcceptCoordinationNativeTurn :execrows
UPDATE coordination_work_requests SET phase = 'running', target_launch_id = sqlc.arg(target_launch_id), target_native_id = sqlc.arg(target_native_id),
    target_provider_turn_id = sqlc.arg(target_provider_turn_id), accepted_at = COALESCE(accepted_at, sqlc.arg(accepted_at)),
    updated_at = sqlc.arg(accepted_at)
WHERE id = sqlc.arg(id) AND target_session_id = sqlc.arg(target_session_id) AND phase IN ('pending', 'dispatching')
  AND (target_launch_id = '' OR target_launch_id = sqlc.arg(target_launch_id));

-- name: AcceptCoordinationNativeWake :execrows
UPDATE coordination_work_requests SET wake_state = 'accepted', wake_error = '',
    wake_accepted_at = sqlc.arg(accepted_at), updated_at = sqlc.arg(accepted_at)
WHERE id = sqlc.arg(id) AND caller_session_id = sqlc.arg(caller_session_id) AND phase = 'finished' AND wake_state <> 'accepted' AND wake_suppressed = 0;

-- name: CoordinationChatTurn :one
-- Find the delivered IDs first. Testing a correlated EXISTS against every
-- historical turn makes even an idle receipt check scan the whole archive.
WITH RECURSIVE candidate_turn(id) AS (
    SELECT m.turn_id FROM conversation_messages m
    WHERE m.role = 'user' AND m.client_message_id <> ''
      AND m.client_message_id = sqlc.arg(client_message_id)
    UNION
    SELECT t.id FROM conversation_turns t
    WHERE sqlc.arg(turn_id) <> '' AND t.id = sqlc.arg(turn_id)
), delivered_turn(id, depth) AS (
    SELECT t.id, 0 FROM candidate_turn candidate
    JOIN conversation_turns t ON t.id = candidate.id
    WHERE
        (t.handled_by_session_id = sqlc.arg(session_id) OR EXISTS(
            SELECT 1 FROM conversations c WHERE c.id = t.conversation_id AND
            (c.session_id = sqlc.arg(session_id) OR c.current_session_id = sqlc.arg(session_id))))
    UNION ALL
    SELECT t.promoted_to_turn_id, delivered_turn.depth + 1
    FROM delivered_turn JOIN conversation_turns t ON t.id = delivered_turn.id
    WHERE t.batched_input = 1 AND t.promoted_to_turn_id IS NOT NULL AND delivered_turn.depth < 32
)
SELECT t.id, t.state, t.error_message, t.requested_at, t.started_at, t.completed_at,
    COALESCE((SELECT a.text FROM conversation_messages a WHERE a.turn_id = t.id AND a.role = 'assistant'
        ORDER BY a.sequence DESC LIMIT 1), '') AS result_excerpt
FROM delivered_turn JOIN conversation_turns t ON t.id = delivered_turn.id
WHERE t.batched_input = 0 OR t.promoted_to_turn_id IS NULL
ORDER BY delivered_turn.depth DESC LIMIT 1;

-- name: SetCoordinationMessageMetadata :exec
UPDATE coordination_work_requests SET message_metadata_json = ? WHERE id = ?;

-- name: AcceptWorkflowChatTurn :execrows
-- Commit the exact turn alongside its message, before provider dispatch.
UPDATE coordination_work_requests SET phase='running',target_turn_id=sqlc.arg(turn_id),
 accepted_at=sqlc.arg(now),updated_at=sqlc.arg(now)
WHERE coordination_work_requests.id=sqlc.arg(id) AND target_session_id=sqlc.arg(target_session_id)
 AND caller_session_id=sqlc.arg(caller_session_id) AND target_mode='chat'
 AND phase='dispatching' AND target_turn_id='' AND wake_suppressed=1 AND blocked_reason=''
 AND EXISTS (SELECT 1 FROM workflow_commands c JOIN workflow_runs r ON r.id=c.run_id
 WHERE c.agent_request=coordination_work_requests.id AND c.generation=c.agent_generation
 AND c.status='claimed' AND NOT c.superseded AND r.active AND r.root=coordination_work_requests.caller_session_id);

-- name: WorkflowChatTurn :one
-- Unlike ordinary coordination, never follow a promotion to another turn.
SELECT t.state FROM conversation_turns t JOIN conversations c ON c.id=t.conversation_id
 JOIN conversation_messages m ON m.turn_id=t.id AND m.conversation_id=t.conversation_id
WHERE t.id=sqlc.arg(turn_id) AND t.handled_by_session_id=sqlc.arg(session_id)
 AND c.session_id=sqlc.arg(session_id) AND c.current_session_id=sqlc.arg(session_id)
 AND NOT t.batched_input AND m.role='user' AND m.origin='automation' AND NOT m.authored_by_user
 AND m.client_message_id=sqlc.arg(client_message_id) AND m.sender_session_id=sqlc.arg(sender_session_id);

-- name: WorkflowConversationBusy :one
SELECT EXISTS (SELECT 1 FROM coordination_work_requests
 WHERE target_session_id=sqlc.arg(target_session_id) AND coordination_work_requests.id<>sqlc.arg(request_id)
 AND (phase<>'finished' OR outcome='delivery_unknown'))
 OR EXISTS (SELECT 1 FROM conversation_turns t JOIN conversations c ON c.id=t.conversation_id
 WHERE c.current_session_id=sqlc.arg(target_session_id) AND t.state IN ('queued','running'));

-- name: WorkflowTurnInHistory :one
-- Historical receipts survive rollbacks and branch changes. A continuation
-- additionally needs the predecessor on the live path through every fork.
WITH RECURSIVE active_path(branch_id, max_sequence) AS (
    SELECT active_branch_id, latest_sequence FROM conversations
    WHERE conversations.id=sqlc.arg(conversation_id)
    UNION ALL
    SELECT b.parent_branch_id, min(p.max_sequence, b.fork_after_sequence)
    FROM active_path p JOIN conversation_branches b ON b.id=p.branch_id
    -- Only cross forks that preserve provider history. A native fork
    -- after an approximate replay cannot restore its lost ancestors.
    WHERE b.parent_branch_id IS NOT NULL AND b.conversation_id=sqlc.arg(conversation_id)
      AND b.strategy IN ('', 'native', 'full_transfer') AND NOT b.replay_truncated
)
SELECT EXISTS (
    SELECT 1 FROM conversation_messages m
    JOIN active_path p ON p.branch_id=m.branch_id AND m.sequence<=p.max_sequence
    JOIN conversation_turns t ON t.id=m.turn_id
    WHERE t.id=sqlc.arg(turn_id) AND t.conversation_id=sqlc.arg(conversation_id)
      AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND m.role='user'
      AND NOT EXISTS (
          SELECT 1 FROM conversation_activities a
          JOIN active_path reset ON reset.branch_id=a.branch_id AND a.sequence<=reset.max_sequence
          WHERE a.conversation_id=m.conversation_id AND a.sequence>m.sequence
            AND a.kind='system' AND a.provider_item_id=sqlc.arg(reset_item_id)
      )
);

-- name: WorkflowAgentDrainPending :one
-- A new controller must retain a held workflow queue across restart.
-- An in-flight reservation or provider write is not safe to replay.
SELECT EXISTS (
    SELECT 1 FROM conversation_turns t
    JOIN coordination_work_requests w ON w.target_turn_id=t.id AND w.target_session_id=t.handled_by_session_id
    JOIN workflow_commands c ON c.agent_request=w.id
    WHERE t.conversation_id=sqlc.arg(conversation_id) AND t.state='queued'
      AND t.promotion_started_at IS NULL AND t.provider_input_text='' AND t.provider_turn_id=''
      AND w.phase='running' AND w.wake_suppressed AND w.target_mode='chat'
);

-- name: WorkflowConversationOwned :one
-- A workflow can reuse an agent after a turn ends. Its recorded assignment
-- remains workflow history even while no provider call is in flight.
SELECT EXISTS (
    SELECT 1 FROM coordination_work_requests w
    JOIN workflow_commands c ON c.agent_request = w.id
    WHERE w.target_session_id = sqlc.arg(target_session_id)
      AND w.caller_session_id = sqlc.arg(caller_session_id) AND w.wake_suppressed
);
