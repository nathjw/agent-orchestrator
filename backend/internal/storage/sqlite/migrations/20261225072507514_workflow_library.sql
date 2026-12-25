-- +goose Up
-- Keep the family even when the last draft is removed. The floor prevents
-- an old client's optimistic revision matching a newly created draft.
CREATE TABLE workflow_families (
 project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 family TEXT NOT NULL,
 generation INTEGER NOT NULL DEFAULT 1,
 name TEXT NOT NULL DEFAULT '',
 description TEXT NOT NULL DEFAULT '',
 archived BOOLEAN NOT NULL DEFAULT FALSE,
 deleted BOOLEAN NOT NULL DEFAULT FALSE,
 draft_floor INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(project_id,family)
);
INSERT INTO workflow_families(project_id,family)
 SELECT DISTINCT project_id,substr(ref,1,instr(ref,'@')-1) FROM workflow_catalogue;

-- +goose StatementBegin
CREATE TRIGGER workflow_family_insert AFTER INSERT ON workflow_families BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workflowsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER workflow_family_update AFTER UPDATE ON workflow_families BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workflowsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd

-- One projection for inspection and the write fences. A missing graph or
-- unreadable selection is inconclusive, never evidence of zero uses.
CREATE VIEW workflow_selections AS
 SELECT project_id,'Queue item' AS kind,id,
 CASE WHEN json_valid(settings_json) THEN json_extract(settings_json,'$.workflowRef') END AS ref,
 CASE WHEN json_valid(settings_json) THEN json_extract(settings_json,'$.workflowSnapshot') END AS snapshot,
 CASE WHEN json_valid(settings_json) THEN json_type(settings_json)<>'object' ELSE 1 END AS invalid
 FROM work_queue_items
 UNION ALL
 SELECT id,'Project defaults',id,
 CASE WHEN json_valid(config) THEN json_extract(config,'$.workQueueDefaults.workflowRef') END,
 CASE WHEN json_valid(config) THEN json_extract(config,'$.workQueueDefaults.workflowSnapshot') END,
 CASE WHEN config IS NULL THEN 0 WHEN json_valid(config) THEN json_type(config)<>'object'
 OR COALESCE(json_type(config,'$.workQueueDefaults'),'object')<>'object' ELSE 1 END
 FROM projects
 UNION ALL
 SELECT COALESCE(CASE WHEN json_valid(w.payload_json) THEN NULLIF(json_extract(w.payload_json,'$.spawn.projectId'),'') END,s.project_id),
 'Spawn request',w.id,
 CASE WHEN json_valid(w.payload_json) THEN json_extract(w.payload_json,'$.spawn.workflowRef') END,
 CASE WHEN json_valid(w.payload_json) THEN json_extract(w.payload_json,'$.spawn.workflowSnapshot') END,
 CASE WHEN json_valid(w.payload_json) THEN json_type(w.payload_json)<>'object'
 OR COALESCE(json_type(w.payload_json,'$.spawn'),'object')<>'object' ELSE 1 END
 FROM coordination_work_requests w LEFT JOIN sessions s ON s.id=w.caller_session_id WHERE w.operation='spawn'
 UNION ALL
 SELECT s.project_id,'Task',o.root,o.workflow_ref,o.snapshot,o.executor='engine' AND (o.snapshot='' OR o.workflow_ref='')
 FROM workflow_owners o JOIN sessions s ON s.id=o.root
 UNION ALL
 SELECT s.project_id,'Run',r.id,'',r.snapshot,r.snapshot=''
 FROM workflow_runs r JOIN sessions s ON s.id=r.root;

-- If a previously validated request commits after a deletion it must roll
-- back, including when the deleted version is inside its pinned graph.
CREATE VIEW retired_workflow_selections AS
 SELECT u.kind,u.id FROM workflow_selections u JOIN workflow_families f
 ON f.project_id=u.project_id AND f.deleted
 WHERE substr(u.ref,1,instr(u.ref,'@')-1)=f.family OR EXISTS (
  SELECT 1 FROM workflow_snapshots g,json_each(g.graph,'$.Sources') d
  WHERE g.digest=u.snapshot AND substr(d.key,1,instr(d.key,'@')-1)=f.family
 );

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_work_queue_items_insert AFTER INSERT ON work_queue_items
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Queue item' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_work_queue_items_update AFTER UPDATE OF settings_json ON work_queue_items
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Queue item' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_projects_insert AFTER INSERT ON projects
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Project defaults' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_projects_update AFTER UPDATE OF config ON projects
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Project defaults' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_coordination_work_requests_insert AFTER INSERT ON coordination_work_requests
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Spawn request' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_coordination_work_requests_update AFTER UPDATE OF payload_json ON coordination_work_requests
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Spawn request' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_workflow_owners_update AFTER UPDATE OF snapshot,workflow_ref ON workflow_owners
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Task' AND id=NEW.root) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_workflow_runs_insert AFTER INSERT ON workflow_runs
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Run' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_guard_workflow_runs_update AFTER UPDATE OF snapshot ON workflow_runs
WHEN EXISTS (SELECT 1 FROM retired_workflow_selections WHERE kind='Run' AND id=NEW.id) BEGIN
 SELECT RAISE(ABORT,'workflow permanently deleted');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER workflow_guard_work_queue_items_insert;
DROP TRIGGER workflow_guard_work_queue_items_update;
DROP TRIGGER workflow_guard_projects_insert;
DROP TRIGGER workflow_guard_projects_update;
DROP TRIGGER workflow_guard_coordination_work_requests_insert;
DROP TRIGGER workflow_guard_coordination_work_requests_update;
DROP TRIGGER workflow_guard_workflow_owners_update;
DROP TRIGGER workflow_guard_workflow_runs_insert;
DROP TRIGGER workflow_guard_workflow_runs_update;
DROP VIEW retired_workflow_selections;
DROP VIEW workflow_selections;
DROP TABLE workflow_families;
