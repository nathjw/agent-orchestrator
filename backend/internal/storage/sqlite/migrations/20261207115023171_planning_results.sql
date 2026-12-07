-- +goose Up
CREATE TABLE planning_results (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES task_workflows(task_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 epoch INTEGER NOT NULL,
 summary TEXT NOT NULL,
 references_json TEXT NOT NULL CHECK(json_valid(references_json)),
 delivered_at TIMESTAMP NOT NULL,
 UNIQUE(task_id,request_id)
);
-- +goose StatementBegin
CREATE TRIGGER planning_results_insert AFTER INSERT ON planning_results BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.delivered_at WHERE task_id=NEW.task_id;
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.delivered_at FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER planning_results_insert;
DROP TABLE planning_results;
