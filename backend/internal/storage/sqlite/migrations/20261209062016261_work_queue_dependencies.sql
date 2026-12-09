-- +goose Up
CREATE TABLE work_queue_dependencies (
 item_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 dependency_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 PRIMARY KEY(item_id,dependency_id),
 CHECK(item_id <> dependency_id)
);
CREATE INDEX work_queue_dependencies_reverse ON work_queue_dependencies(dependency_id,item_id);

-- +goose StatementBegin
CREATE TRIGGER work_queue_dependency_insert AFTER INSERT ON work_queue_dependencies BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true')),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=NEW.item_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER work_queue_dependency_delete AFTER DELETE ON work_queue_dependencies BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true')),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=OLD.item_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_dependency_delete;
DROP TRIGGER work_queue_dependency_insert;
DROP TABLE work_queue_dependencies;
