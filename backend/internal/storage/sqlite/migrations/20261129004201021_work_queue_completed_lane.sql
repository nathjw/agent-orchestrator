-- +goose Up
ALTER TABLE work_queue_lanes ADD COLUMN completed BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE work_queue_items ADD COLUMN original_lane_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX queue_completed_lane ON work_queue_lanes(project_id) WHERE completed=TRUE;

-- The internal name is not exposed as an editable lane name.
INSERT INTO work_queue_lanes(id,project_id,name,position,created_at,completed)
SELECT 'completed-'||lower(hex(randomblob(16))),project_id,'Completed '||lower(hex(randomblob(16))),0,created_at,TRUE
FROM project_work_queues;

UPDATE work_queue_items SET original_lane_id=lane_id,
 lane_id=(SELECT id FROM work_queue_lanes WHERE project_id=work_queue_items.project_id AND completed=TRUE),
 revision=revision+1
WHERE state='completed';

-- +goose StatementBegin
CREATE TRIGGER work_queue_completed_lane_insert AFTER INSERT ON project_work_queues BEGIN
 INSERT INTO work_queue_lanes(id,project_id,name,position,created_at,completed)
 VALUES('completed-'||lower(hex(randomblob(16))),NEW.project_id,'Completed '||lower(hex(randomblob(16))),0,NEW.created_at,TRUE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_queue_completed_item_insert BEFORE INSERT ON work_queue_items
WHEN NEW.state<>'completed' AND EXISTS(SELECT 1 FROM work_queue_lanes WHERE id=NEW.lane_id AND completed=TRUE)
BEGIN
 SELECT RAISE(ABORT,'completed lanes only accept completed work');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_queue_completed_item_update BEFORE UPDATE OF lane_id,state ON work_queue_items
WHEN NEW.state<>'completed' AND EXISTS(SELECT 1 FROM work_queue_lanes WHERE id=NEW.lane_id AND completed=TRUE)
BEGIN
 SELECT RAISE(ABORT,'completed lanes only accept completed work');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_completed_item_update;
DROP TRIGGER work_queue_completed_item_insert;
DROP TRIGGER work_queue_completed_lane_insert;
UPDATE work_queue_items SET lane_id=COALESCE(
 (SELECT id FROM work_queue_lanes WHERE id=original_lane_id AND project_id=work_queue_items.project_id AND completed=FALSE),
 (SELECT id FROM work_queue_lanes WHERE project_id=work_queue_items.project_id AND completed=FALSE ORDER BY position,id LIMIT 1))
WHERE lane_id IN (SELECT id FROM work_queue_lanes WHERE completed=TRUE);
DELETE FROM work_queue_lanes WHERE completed=TRUE;
DROP INDEX queue_completed_lane;
ALTER TABLE work_queue_items DROP COLUMN original_lane_id;
ALTER TABLE work_queue_lanes DROP COLUMN completed;
