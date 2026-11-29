-- +goose Up
-- Only actual running/stopped transitions create notices. Recovery epochs and errors
-- leave this identity intact; existing queues do not emit historical notices.
CREATE TABLE work_queue_state_notices (
 project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL,
 running BOOLEAN NOT NULL,
 stage INTEGER NOT NULL DEFAULT 0,
 request_id TEXT NOT NULL DEFAULT '',
 target_session_id TEXT NOT NULL DEFAULT '',
 message TEXT NOT NULL DEFAULT '',
 affected_json TEXT NOT NULL DEFAULT '[]',
 published BOOLEAN NOT NULL DEFAULT FALSE
);

-- +goose StatementBegin
CREATE TRIGGER work_queue_state_transition AFTER UPDATE OF running ON project_work_queues
WHEN OLD.running <> NEW.running BEGIN
 INSERT INTO work_queue_state_notices(project_id,generation,running,affected_json)
 VALUES(NEW.project_id,NEW.generation,NEW.running,
  (SELECT json_group_array(json_object('id',i.id,'title',i.title,'lead',i.lead_session_id,
   'agents',json((SELECT json_group_array(json_object('id',s.id,'name',s.display_name))
    FROM sessions s WHERE s.project_id=NEW.project_id AND i.lead_session_id<>''
     AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id)))))
   FROM work_queue_items i WHERE i.project_id=NEW.project_id AND
    (i.state IN ('pending','in_progress') AND i.draft=FALSE OR i.id IN (SELECT item_id FROM work_queue_followup_owners))))
 ON CONFLICT(project_id) DO UPDATE SET generation=excluded.generation,running=excluded.running,
  stage=0,request_id='',target_session_id='',message='',affected_json=excluded.affected_json,published=FALSE;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_queue_state_notice_update AFTER UPDATE ON work_queue_state_notices BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true')),strftime('%Y-%m-%dT%H:%M:%fZ','now'));
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_state_notice_update;
DROP TRIGGER work_queue_state_transition;
DROP TABLE work_queue_state_notices;
