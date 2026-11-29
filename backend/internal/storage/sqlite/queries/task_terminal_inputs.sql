-- name: InsertTaskTerminalInput :exec
INSERT INTO task_terminal_inputs(id,session_id,runtime_launch_id,runtime_handle_id,updated_at)
VALUES(?,?,?,?,?);

-- name: GetTaskTerminalInput :one
SELECT * FROM task_terminal_inputs WHERE id=?;

-- name: FinishTaskTerminalInput :execrows
UPDATE task_terminal_inputs SET finished=1,updated_at=sqlc.arg(updated_at)
WHERE id=sqlc.arg(id) AND finished=0;

-- name: DeleteOldTaskTerminalInputs :exec
DELETE FROM task_terminal_inputs WHERE session_id=sqlc.arg(session_id)
AND (runtime_launch_id<>sqlc.arg(runtime_launch_id) OR runtime_handle_id<>sqlc.arg(runtime_handle_id));

-- Keep all unfinished writes and the newest finished watermark per generation.
-- All timestamps in this table are written in UTC by the same receipt API.
-- name: PruneFinishedTaskTerminalInputs :exec
DELETE FROM task_terminal_inputs WHERE task_terminal_inputs.session_id=sqlc.arg(session_id)
AND task_terminal_inputs.runtime_launch_id=sqlc.arg(runtime_launch_id) AND task_terminal_inputs.runtime_handle_id=sqlc.arg(runtime_handle_id)
AND task_terminal_inputs.finished=1 AND task_terminal_inputs.id NOT IN (
 SELECT newest.id FROM task_terminal_inputs newest WHERE newest.session_id=sqlc.arg(session_id)
 AND newest.runtime_launch_id=sqlc.arg(runtime_launch_id) AND newest.runtime_handle_id=sqlc.arg(runtime_handle_id)
 AND newest.finished=1 ORDER BY newest.updated_at DESC,newest.id DESC LIMIT 1
);

-- name: ListTaskTerminalInputEvidence :many
SELECT i.session_id,i.finished,i.updated_at,s.activity_last_at FROM task_terminal_inputs i JOIN sessions s ON s.id=i.session_id
WHERE (s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id))
AND s.runtime_launch_id=i.runtime_launch_id AND s.runtime_handle_id=i.runtime_handle_id
AND s.session_mode='tui' AND s.activity_state<>'exited';
