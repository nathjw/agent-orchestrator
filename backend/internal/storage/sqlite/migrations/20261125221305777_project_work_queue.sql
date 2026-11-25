-- +goose Up
CREATE TABLE project_work_queues (
    project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    running BOOLEAN NOT NULL DEFAULT FALSE,
    generation INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    completion_rule TEXT NOT NULL DEFAULT 'ready' CHECK (completion_rule IN ('ready','merged','turn')),
    error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE TABLE work_queue_lanes (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES project_work_queues(project_id) ON DELETE CASCADE,
    name TEXT NOT NULL COLLATE NOCASE,
    position INTEGER NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE(project_id, name),
    UNIQUE(id, project_id)
);
CREATE TABLE work_queue_items (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES project_work_queues(project_id) ON DELETE CASCADE,
    lane_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    prompt TEXT NOT NULL CHECK(length(prompt) BETWEEN 1 AND 102400),
    settings_json TEXT NOT NULL CHECK(json_valid(settings_json)),
    creation_hash TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','in_progress','completed')),
    phase TEXT NOT NULL DEFAULT 'pending' CHECK(phase IN ('pending','starting','running','stopping','paused','blocked','completed')),
    outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','cancelled')),
    error TEXT NOT NULL DEFAULT '',
    lead_session_id TEXT NOT NULL DEFAULT '',
    orchestrator_id TEXT NOT NULL DEFAULT '',
    attempt TEXT NOT NULL DEFAULT '',
    dispatch_id TEXT NOT NULL DEFAULT '',
    dispatch_accepted BOOLEAN NOT NULL DEFAULT FALSE,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    resume_generation INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    started_at DATETIME,
    completed_at DATETIME,
    FOREIGN KEY (lane_id, project_id) REFERENCES work_queue_lanes(id, project_id),
    CHECK((state='completed')=(phase='completed')),
    CHECK((state='completed')=(outcome<>'')),
    CHECK((state='completed')=(completed_at IS NOT NULL)),
    CHECK(state<>'pending' OR phase='pending')
);
-- The database, not a process-local mutex, owns both concurrency limits.
CREATE UNIQUE INDEX queue_one_active_per_lane ON work_queue_items(lane_id) WHERE state='in_progress';
CREATE UNIQUE INDEX queue_one_start_per_project ON work_queue_items(project_id) WHERE phase='starting';
CREATE UNIQUE INDEX queue_one_item_per_lead ON work_queue_items(lead_session_id) WHERE lead_session_id<>'';
CREATE INDEX queue_item_order ON work_queue_items(project_id,lane_id,state,position,id);

-- Reuse the extensible project-scoped session_updated envelope with an explicit
-- queue marker. The shared CDC table and its event history are never rebuilt.
-- +goose StatementBegin
CREATE TRIGGER project_work_queue_insert AFTER INSERT ON project_work_queues BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true')),NEW.updated_at);
END;
CREATE TRIGGER project_work_queue_update AFTER UPDATE ON project_work_queues BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true')),NEW.updated_at);
END;
CREATE TRIGGER work_queue_lane_insert AFTER INSERT ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'laneId',NEW.id),NEW.created_at);
END;
CREATE TRIGGER work_queue_lane_update AFTER UPDATE ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'laneId',NEW.id),strftime('%Y-%m-%dT%H:%M:%fZ','now'));
END;
CREATE TRIGGER work_queue_lane_delete AFTER DELETE ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT OLD.project_id,NULL,'session_updated',json_object('projectId',OLD.project_id,'workQueueChanged',json('true'),'laneId',OLD.id),strftime('%Y-%m-%dT%H:%M:%fZ','now')
 WHERE EXISTS(SELECT 1 FROM project_work_queues WHERE project_id=OLD.project_id);
END;
CREATE TRIGGER work_queue_item_insert AFTER INSERT ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;
CREATE TRIGGER work_queue_item_update AFTER UPDATE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;
CREATE TRIGGER work_queue_item_delete AFTER DELETE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT OLD.project_id,NULL,'session_updated',json_object('projectId',OLD.project_id,'workQueueChanged',json('true'),'itemId',OLD.id),strftime('%Y-%m-%dT%H:%M:%fZ','now')
 WHERE EXISTS(SELECT 1 FROM project_work_queues WHERE project_id=OLD.project_id);
END;
CREATE TRIGGER work_queue_coordination_insert AFTER INSERT ON coordination_work_requests BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;
CREATE TRIGGER work_queue_coordination_update AFTER UPDATE ON coordination_work_requests
WHEN OLD.phase<>NEW.phase OR OLD.wake_state<>NEW.wake_state BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_coordination_update;
DROP TRIGGER work_queue_coordination_insert;
DROP TRIGGER work_queue_item_delete;
DROP TRIGGER work_queue_item_update;
DROP TRIGGER work_queue_item_insert;
DROP TRIGGER work_queue_lane_delete;
DROP TRIGGER work_queue_lane_update;
DROP TRIGGER work_queue_lane_insert;
DROP TRIGGER project_work_queue_update;
DROP TRIGGER project_work_queue_insert;
DROP TABLE work_queue_items;
DROP TABLE work_queue_lanes;
DROP TABLE project_work_queues;
