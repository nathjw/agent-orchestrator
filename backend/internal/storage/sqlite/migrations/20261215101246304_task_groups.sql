-- +goose Up
-- Keep retired request IDs so a delayed retry cannot recreate a deleted group.
CREATE TABLE task_groups (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
    name_key TEXT NOT NULL,
    request_id TEXT NOT NULL,
    original_name TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    retired BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE(project_id, request_id)
);
CREATE UNIQUE INDEX task_group_names ON task_groups(project_id, name_key) WHERE NOT retired;

-- Clearing a membership retains its revision without touching session ownership.
CREATE TABLE task_group_memberships (
    task_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    group_id TEXT REFERENCES task_groups(id),
    revision INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX task_group_members ON task_group_memberships(group_id);
ALTER TABLE work_queue_items ADD COLUMN task_group_id TEXT REFERENCES task_groups(id);
CREATE INDEX task_group_assignments ON work_queue_items(task_group_id);

-- +goose StatementBegin
CREATE TRIGGER task_groups_insert AFTER INSERT ON task_groups BEGIN
    INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
    VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'taskGroupsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_groups_update AFTER UPDATE ON task_groups BEGIN
    INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
    VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'taskGroupsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_group_memberships_insert AFTER INSERT ON task_group_memberships BEGIN
    INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
    SELECT project_id,id,'session_updated',json_object('id',id,'sessionId',id,'taskGroupChanged',json('true')),datetime('now')
    FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_group_memberships_update AFTER UPDATE ON task_group_memberships BEGIN
    INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
    SELECT project_id,id,'session_updated',json_object('id',id,'sessionId',id,'taskGroupChanged',json('true')),datetime('now')
    FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP INDEX task_group_assignments;
ALTER TABLE work_queue_items DROP COLUMN task_group_id;
DROP TABLE task_group_memberships;
DROP TABLE task_groups;
