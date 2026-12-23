-- +goose Up
-- The old command journal did not bind an AO session and turn. Fence v1
-- ownership before any recovery. Shutdown must finish outside the migration.
CREATE TABLE obsolete_workflow_roots(root TEXT PRIMARY KEY);
CREATE TABLE obsolete_workflow_graphs(digest TEXT PRIMARY KEY);
INSERT INTO obsolete_workflow_graphs SELECT digest FROM workflow_snapshots
 WHERE CASE WHEN json_valid(graph) THEN coalesce(json_extract(graph,'$.Version'),1)=1 ELSE 1 END;
INSERT INTO obsolete_workflow_roots
 SELECT root FROM workflow_owners WHERE executor='engine'
 AND (snapshot IN (SELECT digest FROM obsolete_workflow_graphs)
      OR snapshot NOT IN (SELECT digest FROM workflow_snapshots))
 UNION SELECT root FROM workflow_runs WHERE executor='engine' AND snapshot IN (SELECT digest FROM obsolete_workflow_graphs);

-- Published documents and copies are canonical JSON. Drafts may be
-- incomplete YAML. Include transitive callers in the same project only.
CREATE TEMP TABLE obsolete_definitions AS
 WITH RECURSIVE docs AS (
   SELECT *,replace(replace(replace(replace(source,' ',''),'"',''),'''',''),char(9),'') AS compact
   FROM workflow_catalogue
 ), affected(project_id,ref) AS (
   SELECT project_id,ref FROM docs WHERE json_array_length(presets)>0 OR
   CASE WHEN json_valid(source) THEN EXISTS (
     SELECT 1 FROM json_tree(source) WHERE (key='session' AND value='fresh') OR key='roles'
   ) ELSE instr(compact,'session:fresh') OR instr(compact,'roles:') END
   UNION
   SELECT d.project_id,d.ref FROM docs d JOIN affected a ON d.project_id=a.project_id
   WHERE CASE WHEN json_valid(d.source) THEN EXISTS (
     SELECT 1 FROM json_tree(d.source) WHERE key='call' AND value=a.ref
   ) ELSE instr(d.compact,'call:'||a.ref) END
 ) SELECT * FROM affected;
DELETE FROM workflow_catalogue WHERE (project_id,ref) IN (SELECT * FROM obsolete_definitions);

CREATE TEMP TABLE obsolete_items AS
 SELECT id FROM work_queue_items WHERE lead_session_id IN (SELECT root FROM obsolete_workflow_roots)
 OR json_extract(settings_json,'$.workflowSnapshot') IN (SELECT digest FROM obsolete_workflow_graphs)
 OR (COALESCE(json_extract(settings_json,'$.workflowSnapshot'),'')='' AND
 (project_id,json_extract(settings_json,'$.workflowRef')) IN (SELECT * FROM obsolete_definitions));

UPDATE coordination_work_requests SET phase='finished',outcome='cancelled',completed_at=CURRENT_TIMESTAMP,
 wake_suppressed=1,wake_state='unavailable',payload_json='{}',result_excerpt=''
 WHERE id IN (SELECT request_id FROM workflow_owners WHERE root IN (SELECT root FROM obsolete_workflow_roots))
 OR id IN (SELECT 'queue-lead-'||id FROM obsolete_items)
 OR (phase<>'finished' AND CASE WHEN json_valid(payload_json) THEN COALESCE(json_extract(payload_json,'$.spawn.workflowRef'),'')<>''
     AND coalesce(json_extract(payload_json,'$.spawn.workflowSnapshot'),'') NOT IN
        (SELECT digest FROM workflow_snapshots WHERE digest NOT IN (SELECT digest FROM obsolete_workflow_graphs)) END)
 OR caller_session_id IN (SELECT id FROM sessions WHERE coalesce(task_parent_id,id) IN (SELECT root FROM obsolete_workflow_roots))
 OR target_session_id IN (SELECT id FROM sessions WHERE coalesce(task_parent_id,id) IN (SELECT root FROM obsolete_workflow_roots));

-- Keep a cancelled prerequisite only where a surviving dependency needs it.
DELETE FROM work_queue_dependencies WHERE item_id IN (SELECT id FROM obsolete_items);
DELETE FROM work_queue_items WHERE id IN (SELECT id FROM obsolete_items)
 AND NOT EXISTS (SELECT 1 FROM work_queue_dependencies WHERE dependency_id=work_queue_items.id);
UPDATE work_queue_items SET original_lane_id=CASE WHEN state='completed' THEN original_lane_id ELSE lane_id END,
 lane_id=(SELECT id FROM work_queue_lanes WHERE project_id=work_queue_items.project_id AND completed),
 state='completed',phase='completed',outcome='cancelled',draft=0,
 completed_at=CURRENT_TIMESTAMP,settings_json='{}',prompt='Removed experimental workflow',attachments_json='[]',
 lead_session_id='',cancel_requested=0,dispatch_id='',attempt='',revision=revision+1
 WHERE id IN (SELECT id FROM obsolete_items);
DROP TABLE obsolete_items;
DROP TABLE obsolete_definitions;

DROP TABLE IF EXISTS workflow_reader_receipts;
ALTER TABLE workflow_commands ADD COLUMN agent_request TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN review_pass TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN result_turn TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_commands ADD COLUMN result_json TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX workflow_agent_request ON workflow_commands(agent_request) WHERE agent_request<>'';

-- +goose Down
-- Irreversible data deletion. Never restore the previous executor.
DROP INDEX workflow_agent_request;
ALTER TABLE workflow_commands DROP COLUMN result_json;
ALTER TABLE workflow_commands DROP COLUMN result_turn;
ALTER TABLE workflow_commands DROP COLUMN review_pass;
ALTER TABLE workflow_commands DROP COLUMN agent_request;
DROP TABLE obsolete_workflow_graphs;
DROP TABLE obsolete_workflow_roots;
