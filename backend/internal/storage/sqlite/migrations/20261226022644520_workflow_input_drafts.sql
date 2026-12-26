-- +goose Up
-- Only a pending workflow draft may be missing its brief. Replace the
-- column in place so queue identities, foreign keys and owners stay intact.
-- SQLite checks ADD COLUMN against existing rows before the copy.
DROP TRIGGER work_queue_item_update;
ALTER TABLE work_queue_items RENAME COLUMN prompt TO saved_prompt;
ALTER TABLE work_queue_items ADD COLUMN prompt TEXT NOT NULL DEFAULT ' '
 CHECK (length(prompt) BETWEEN 1 AND 102400 OR
        (length(prompt)=0 AND draft AND COALESCE(json_extract(settings_json,'$.workflowRef'),'') <> ''));
UPDATE work_queue_items SET prompt=saved_prompt;
ALTER TABLE work_queue_items DROP COLUMN saved_prompt;
-- +goose StatementBegin
CREATE TRIGGER work_queue_item_update AFTER UPDATE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;
-- +goose StatementEnd

-- +goose Down
-- Copying back fails atomically if a draft still needs a brief.
DROP TRIGGER work_queue_item_update;
ALTER TABLE work_queue_items RENAME COLUMN prompt TO saved_prompt;
ALTER TABLE work_queue_items ADD COLUMN prompt TEXT NOT NULL DEFAULT ' ' CHECK(length(prompt) BETWEEN 1 AND 102400);
UPDATE work_queue_items SET prompt=saved_prompt;
ALTER TABLE work_queue_items DROP COLUMN saved_prompt;
-- +goose StatementBegin
CREATE TRIGGER work_queue_item_update AFTER UPDATE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;
-- +goose StatementEnd
