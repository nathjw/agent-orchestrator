-- +goose Up
-- A request can hold a queue through either endpoint. Emit once per affected
-- project, including a target bound after a spawn. Fairness touches are silent.
DROP TRIGGER work_queue_coordination_insert;
-- +goose StatementBegin
CREATE TRIGGER work_queue_coordination_insert AFTER INSERT ON coordination_work_requests
BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT DISTINCT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id
 WHERE s.id IN (NEW.caller_session_id, NEW.target_session_id);
END;
-- +goose StatementEnd

DROP TRIGGER work_queue_coordination_update;
-- +goose StatementBegin
CREATE TRIGGER work_queue_coordination_update AFTER UPDATE ON coordination_work_requests
WHEN OLD.phase<>NEW.phase OR OLD.wake_state<>NEW.wake_state OR OLD.target_session_id<>NEW.target_session_id
BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT DISTINCT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id
 WHERE s.id IN (NEW.caller_session_id, NEW.target_session_id, OLD.target_session_id);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_coordination_insert;
-- +goose StatementBegin
CREATE TRIGGER work_queue_coordination_insert AFTER INSERT ON coordination_work_requests BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;
-- +goose StatementEnd

DROP TRIGGER work_queue_coordination_update;
-- +goose StatementBegin
CREATE TRIGGER work_queue_coordination_update AFTER UPDATE ON coordination_work_requests
WHEN OLD.phase<>NEW.phase OR OLD.wake_state<>NEW.wake_state BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;
-- +goose StatementEnd
