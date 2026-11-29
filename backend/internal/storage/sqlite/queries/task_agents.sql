-- name: SetTaskAgentState :execrows
UPDATE sessions SET task_agent_locked = sqlc.arg(locked), task_agent_archived = sqlc.arg(archived), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND task_parent_id IS NOT NULL;

-- name: SetTaskAgentTerminalOutput :execrows
UPDATE sessions SET task_agent_terminal_output = sqlc.arg(output), task_agent_terminal_generation = sqlc.arg(generation)
WHERE id = sqlc.arg(id) AND task_parent_id IS NOT NULL;

-- name: TaskAgentInputBlocked :one
SELECT EXISTS (
 SELECT 1 FROM sessions c LEFT JOIN sessions p ON p.id = c.task_parent_id
 JOIN task_workflows t ON t.task_id=COALESCE(c.task_parent_id,c.id)
 WHERE c.id = ?
 AND (t.lifecycle<>'open'
  OR EXISTS(SELECT 1 FROM task_operations o WHERE o.task_id=t.task_id AND o.phase NOT IN ('succeeded','failed','cancelled'))
  OR (c.task_parent_id IS NOT NULL AND (c.task_agent_locked=1 OR c.task_agent_archived=1 OR c.task_agent_stop_pending=1 OR p.id IS NULL OR p.is_terminated=1)))
);

-- name: SetTaskAgentStopPending :execrows
UPDATE sessions SET task_agent_stop_pending = sqlc.arg(pending)
WHERE id = sqlc.arg(id) AND task_parent_id IS NOT NULL;
