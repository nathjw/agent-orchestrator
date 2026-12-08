-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN root_hold_operation_id TEXT NOT NULL DEFAULT '';
ALTER TABLE work_queue_items ADD COLUMN last_task_hold_at TIMESTAMP;
-- Replace constrained columns without dropping parent tables or cascading history.
DROP TRIGGER tasks_session_insert;
DROP TRIGGER task_workflows_cdc;
ALTER TABLE task_workflows ADD COLUMN lifecycle_next TEXT NOT NULL DEFAULT 'open' CHECK(lifecycle_next IN ('open','on_hold','completed','archived'));
ALTER TABLE task_workflows ADD COLUMN previous_lifecycle_next TEXT NOT NULL DEFAULT 'open' CHECK(previous_lifecycle_next IN ('open','on_hold','completed'));
UPDATE task_workflows SET lifecycle_next=lifecycle,previous_lifecycle_next=previous_lifecycle;
ALTER TABLE task_workflows DROP COLUMN lifecycle;
ALTER TABLE task_workflows DROP COLUMN previous_lifecycle;
ALTER TABLE task_workflows RENAME COLUMN lifecycle_next TO lifecycle;
ALTER TABLE task_workflows RENAME COLUMN previous_lifecycle_next TO previous_lifecycle;
ALTER TABLE task_operations ADD COLUMN command_next TEXT NOT NULL DEFAULT 'complete' CHECK(command_next IN ('hold','release_hold','complete','archive','stop_and_archive','reopen','restore'));
UPDATE task_operations SET command_next=command;
ALTER TABLE task_operations DROP COLUMN command;
ALTER TABLE task_operations RENAME COLUMN command_next TO command;

-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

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

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN root_hold_operation_id;
ALTER TABLE work_queue_items DROP COLUMN last_task_hold_at;
-- Downgrade refuses held state/history rather than silently changing its meaning.
-- Replace constrained columns without dropping parent tables or cascading history.
DROP TRIGGER tasks_session_insert;
DROP TRIGGER task_workflows_cdc;
ALTER TABLE task_workflows ADD COLUMN lifecycle_next TEXT NOT NULL DEFAULT 'open' CHECK(lifecycle_next IN ('open','completed','archived'));
ALTER TABLE task_workflows ADD COLUMN previous_lifecycle_next TEXT NOT NULL DEFAULT 'open' CHECK(previous_lifecycle_next IN ('open','completed'));
UPDATE task_workflows SET lifecycle_next=lifecycle,previous_lifecycle_next=previous_lifecycle;
ALTER TABLE task_workflows DROP COLUMN lifecycle;
ALTER TABLE task_workflows DROP COLUMN previous_lifecycle;
ALTER TABLE task_workflows RENAME COLUMN lifecycle_next TO lifecycle;
ALTER TABLE task_workflows RENAME COLUMN previous_lifecycle_next TO previous_lifecycle;
ALTER TABLE task_operations ADD COLUMN command_next TEXT NOT NULL DEFAULT 'complete' CHECK(command_next IN ('complete','archive','stop_and_archive','reopen','restore'));
UPDATE task_operations SET command_next=command;
ALTER TABLE task_operations DROP COLUMN command;
ALTER TABLE task_operations RENAME COLUMN command_next TO command;

-- +goose StatementBegin
CREATE TRIGGER tasks_session_insert AFTER INSERT ON sessions
WHEN NEW.task_parent_id IS NULL AND NEW.kind='worker' BEGIN
 INSERT INTO task_workflows(task_id,lifecycle,updated_at)
 VALUES(NEW.id,CASE WHEN NEW.is_terminated THEN 'archived' ELSE 'open' END,NEW.updated_at);
END;
-- +goose StatementEnd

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
