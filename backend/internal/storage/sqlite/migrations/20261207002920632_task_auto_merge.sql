-- +goose Up
CREATE TABLE task_auto_merge (
 task_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 enabled BOOLEAN NOT NULL DEFAULT FALSE,
 revision INTEGER NOT NULL DEFAULT 1,
 state TEXT NOT NULL DEFAULT 'off',
 reason TEXT NOT NULL DEFAULT 'Daemon Auto Merge is off'
);
-- +goose StatementBegin
CREATE TRIGGER task_auto_merge_inserted AFTER INSERT ON task_auto_merge BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('sessionId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_auto_merge_changed AFTER UPDATE ON task_auto_merge
WHEN OLD.enabled<>NEW.enabled OR OLD.state<>NEW.state OR OLD.reason<>NEW.reason BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('sessionId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose Down
DROP TRIGGER task_auto_merge_changed;
DROP TRIGGER task_auto_merge_inserted;
DROP TABLE task_auto_merge;
