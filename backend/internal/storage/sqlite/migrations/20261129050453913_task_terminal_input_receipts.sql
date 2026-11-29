-- +goose Up
-- Persist input before external I/O. An unfinished receipt survives a daemon
-- crash; runtime liveness alone cannot prove that its accepted work settled.
CREATE TABLE task_terminal_inputs (
 id TEXT PRIMARY KEY,
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 runtime_launch_id TEXT NOT NULL,
 runtime_handle_id TEXT NOT NULL,
 finished BOOLEAN NOT NULL DEFAULT 0,
 updated_at TIMESTAMP NOT NULL
);
CREATE INDEX task_terminal_inputs_session ON task_terminal_inputs(session_id);

-- +goose StatementBegin
CREATE TRIGGER task_terminal_inputs_insert AFTER INSERT ON task_terminal_inputs BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at
 WHERE task_id=(SELECT COALESCE(task_parent_id,id) FROM sessions WHERE id=NEW.session_id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER task_terminal_inputs_update AFTER UPDATE ON task_terminal_inputs BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at
 WHERE task_id=(SELECT COALESCE(task_parent_id,id) FROM sessions WHERE id=NEW.session_id);
END;
-- +goose StatementEnd

-- Older daemons did not journal pane writes. A surviving open TUI cannot use
-- its old idle row as proof that no write was in flight at upgrade. Explicit
-- agent exit (or a new runtime generation) provides the missing stop boundary.
INSERT INTO task_terminal_inputs(id,session_id,runtime_launch_id,runtime_handle_id,updated_at)
SELECT 'upgrade:'||s.id,s.id,s.runtime_launch_id,s.runtime_handle_id,CURRENT_TIMESTAMP
FROM sessions s JOIN task_workflows t ON t.task_id=COALESCE(s.task_parent_id,s.id)
WHERE t.lifecycle='open' AND s.session_mode='tui' AND s.activity_state<>'exited'
 AND s.runtime_handle_id<>'';

-- +goose Down
DROP TRIGGER task_terminal_inputs_update;
DROP TRIGGER task_terminal_inputs_insert;
DROP TABLE task_terminal_inputs;
