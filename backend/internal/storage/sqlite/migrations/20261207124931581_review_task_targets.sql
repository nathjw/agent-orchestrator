-- +goose Up
CREATE TABLE review_targets (
 task_id TEXT PRIMARY KEY REFERENCES task_workflows(task_id) ON DELETE CASCADE,
 project_id TEXT NOT NULL,
 pr_url TEXT NOT NULL,
 provider TEXT NOT NULL,
 host TEXT NOT NULL,
 repo TEXT NOT NULL,
 number INTEGER NOT NULL CHECK(number > 0),
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 updated_at TIMESTAMP NOT NULL
);
CREATE TABLE review_requests (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES review_targets(task_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 target_sha TEXT NOT NULL,
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 publish BOOLEAN NOT NULL,
 error TEXT NOT NULL DEFAULT '',
 publication_id TEXT NOT NULL DEFAULT '',
 publication_error TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','failed','cancelled')),
 created_at TIMESTAMP NOT NULL,
 UNIQUE(task_id,request_id)
);
-- +goose StatementBegin
CREATE TRIGGER review_targets_insert AFTER INSERT ON review_targets BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.updated_at FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER review_requests_insert AFTER INSERT ON review_requests BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.created_at WHERE task_id=NEW.task_id;
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.created_at FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER review_requests_update AFTER UPDATE ON review_requests BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),strftime('%Y-%m-%d %H:%M:%f','now') FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose Down
DROP TRIGGER review_requests_update;
DROP TRIGGER review_requests_insert;
DROP TRIGGER review_targets_insert;
DROP TABLE review_requests;
DROP TABLE review_targets;
