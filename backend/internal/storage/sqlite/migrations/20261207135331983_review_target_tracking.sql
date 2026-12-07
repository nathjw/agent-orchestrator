-- +goose Up
ALTER TABLE task_workflows ADD COLUMN review_auto_archive_on_merge BOOLEAN NOT NULL DEFAULT 1;
-- +goose StatementBegin
CREATE TRIGGER review_targets_update AFTER UPDATE ON review_targets BEGIN
 UPDATE task_workflows SET revision=revision+1,updated_at=NEW.updated_at WHERE task_id=NEW.task_id;
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('id',id),NEW.updated_at FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER review_targets_update;
ALTER TABLE task_workflows DROP COLUMN review_auto_archive_on_merge;
