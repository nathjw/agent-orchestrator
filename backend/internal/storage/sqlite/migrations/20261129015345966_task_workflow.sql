-- +goose Up
CREATE TABLE task_workflows (
    task_id TEXT PRIMARY KEY NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    lifecycle TEXT NOT NULL DEFAULT 'open' CHECK(lifecycle IN ('open','completed','archived')),
    previous_lifecycle TEXT NOT NULL DEFAULT 'open' CHECK(previous_lifecycle IN ('open','completed')),
    epoch INTEGER NOT NULL DEFAULT 1 CHECK(epoch > 0),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
    completion_reason TEXT NOT NULL DEFAULT '',
    completed_at TIMESTAMP,
    updated_at TIMESTAMP NOT NULL
);

-- Existing archived history is retained; merged or idle sessions are not
-- backfilled as completed without a confirmed stop transition.
INSERT INTO task_workflows(task_id,lifecycle,updated_at)
SELECT id,CASE WHEN is_terminated THEN 'archived' ELSE 'open' END,updated_at
FROM sessions WHERE task_parent_id IS NULL AND kind='worker';

CREATE TABLE task_operations (
    id TEXT PRIMARY KEY NOT NULL,
    task_id TEXT NOT NULL REFERENCES task_workflows(task_id) ON DELETE CASCADE,
    request_id TEXT NOT NULL UNIQUE,
    request_hash TEXT NOT NULL,
    command TEXT NOT NULL CHECK(command IN ('complete','archive','stop_and_archive','reopen','restore')),
    phase TEXT NOT NULL CHECK(phase IN ('requested','draining','stopping','committing','recovery_required','succeeded','failed','cancelled')),
    epoch INTEGER NOT NULL CHECK(epoch > 0),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
    reason TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL
);
CREATE UNIQUE INDEX task_operation_owner ON task_operations(task_id)
WHERE phase NOT IN ('succeeded','failed','cancelled');
CREATE INDEX task_operations_history ON task_operations(task_id,created_at);

CREATE TABLE task_operation_members (
    operation_id TEXT NOT NULL REFERENCES task_operations(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    runtime_launch_id TEXT NOT NULL,
    controller_generation TEXT NOT NULL,
    stopped BOOLEAN NOT NULL DEFAULT 0,
    PRIMARY KEY(operation_id,session_id)
);

-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER tasks_agent_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NOT NULL BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at WHERE task_id=NEW.task_parent_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER tasks_agent_delete AFTER DELETE ON sessions
WHEN OLD.task_parent_id IS NOT NULL BEGIN
 UPDATE task_workflows SET revision=revision+1 WHERE task_id=OLD.task_parent_id;
END;
-- +goose StatementEnd

-- The root's row revision is not the aggregate revision. Child updates also
-- invalidate the task snapshot; timestamp equality cannot hide a mutation.
-- +goose StatementBegin
CREATE TRIGGER tasks_session_revision AFTER UPDATE OF revision ON sessions
WHEN NEW.revision <> OLD.revision BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at
 WHERE task_id=COALESCE(NEW.task_parent_id,NEW.id);
END;
-- +goose StatementEnd

-- Task and operation changes use the existing trigger-owned CDC stream.
-- +goose StatementBegin
CREATE TRIGGER task_workflows_cdc AFTER UPDATE ON task_workflows
WHEN NEW.lifecycle <> OLD.lifecycle OR NEW.epoch <> OLD.epoch
 OR NEW.completion_reason <> OLD.completion_reason
 OR NEW.completed_at IS NOT OLD.completed_at BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id,'taskRevision',NEW.revision),NEW.updated_at
 FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER task_operations_insert AFTER INSERT ON task_operations BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at WHERE task_id=NEW.task_id;
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.updated_at
 FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER task_operations_update AFTER UPDATE ON task_operations BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at WHERE task_id=NEW.task_id;
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.updated_at
 FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER task_operations_update;
DROP TRIGGER task_operations_insert;
DROP TRIGGER task_workflows_cdc;
DROP TRIGGER tasks_session_revision;
DROP TRIGGER tasks_session_insert;
DROP TRIGGER tasks_agent_insert;
DROP TRIGGER tasks_agent_delete;
DROP TABLE task_operation_members;
DROP TABLE task_operations;
DROP TABLE task_workflows;
