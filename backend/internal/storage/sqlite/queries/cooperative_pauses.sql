-- name: GetCooperativePause :one
SELECT * FROM cooperative_pauses WHERE id = ?;

-- name: InsertCooperativePause :exec
INSERT INTO cooperative_pauses(id, caller_session_id, target_session_id, checkpoint, reason, resume_delivery_id, state, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, 'requested', ?, ?);

-- name: ListCooperativePauses :many
SELECT * FROM cooperative_pauses WHERE state NOT IN ('resumed', 'cancelled') OR published_state <> state
ORDER BY updated_at, id;

-- name: TransitionCooperativePause :execrows
UPDATE cooperative_pauses SET state = sqlc.arg(next_state), updated_at = sqlc.arg(now),
    acknowledged_turn_id = sqlc.arg(acknowledged_turn_id), resume_message = sqlc.arg(resume_message)
WHERE id = sqlc.arg(id) AND state = sqlc.arg(previous_state);

-- name: CooperativePauseHeld :one
SELECT EXISTS(SELECT 1 FROM cooperative_pauses WHERE target_session_id = ? AND state IN ('acknowledged', 'paused', 'resuming'));

-- name: CooperativePauseTurn :one
SELECT t.id FROM conversation_turns t JOIN conversations c ON c.id = t.conversation_id
WHERE (c.session_id = sqlc.arg(session_id) OR c.current_session_id = sqlc.arg(session_id))
AND t.state = 'running' AND t.handled_by_review_id IS NULL
ORDER BY t.requested_at DESC LIMIT 1;

-- name: CooperativePauseTurnEnded :one
SELECT EXISTS(SELECT 1 FROM conversation_turns WHERE id = ? AND state IN ('completed', 'failed', 'interrupted', 'cancelled', 'recovered'));

-- name: CooperativePauseConsumesCompletion :one
SELECT EXISTS(SELECT 1 FROM cooperative_pauses WHERE caller_session_id = ? AND target_session_id = ? AND acknowledged_turn_id = ? AND state IN ('acknowledged', 'paused', 'resuming', 'resumed'));

-- name: PublishCooperativePause :exec
UPDATE cooperative_pauses SET published_state = ? WHERE id = ? AND state = ?;

-- name: CooperativePauseActive :one
SELECT EXISTS(SELECT 1 FROM cooperative_pauses WHERE target_session_id = ? AND (state NOT IN ('resumed', 'cancelled') OR published_state <> state));
