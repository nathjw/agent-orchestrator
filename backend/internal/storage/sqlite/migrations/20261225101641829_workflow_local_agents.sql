-- +goose Up
-- Keep exact tombstones so an old approval, draft or default can never
-- silently resolve to a new document published at the removed revision.
CREATE TABLE removed_workflow_versions(
 project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 ref TEXT NOT NULL, PRIMARY KEY(project_id,ref)
);
INSERT INTO removed_workflow_versions
 WITH RECURSIVE docs AS (
  SELECT project_id,ref,presets,ao_agent_dependencies(source) AS deps
  FROM workflow_catalogue WHERE substr(ref,1,9)<>'template:'
 ), affected(project_id,ref) AS (
  SELECT project_id,ref FROM docs WHERE json_extract(deps,'$.obsolete')
   OR CASE WHEN json_valid(presets) THEN json_array_length(presets)>0 END
  UNION
  SELECT d.project_id,d.ref FROM docs d JOIN affected a ON a.project_id=d.project_id
   WHERE EXISTS(SELECT 1 FROM json_each(d.deps,'$.calls') WHERE value=a.ref)
 ) SELECT * FROM affected;
UPDATE workflow_families SET generation=generation+1,
 draft_floor=max(draft_floor,(SELECT max(c.revision) FROM workflow_catalogue c
 WHERE c.project_id=workflow_families.project_id AND substr(c.ref,1,instr(c.ref,'@')-1)=workflow_families.family))
 WHERE (project_id,family) IN (SELECT project_id,substr(ref,1,instr(ref,'@')-1) FROM removed_workflow_versions);
DELETE FROM workflow_catalogue WHERE (project_id,ref) IN (SELECT * FROM removed_workflow_versions);
-- A family with only drafts has no publication on which to request restore.
UPDATE workflow_families AS f SET archived=0
 WHERE archived AND (project_id,family) IN (SELECT project_id,substr(ref,1,instr(ref,'@')-1) FROM removed_workflow_versions)
 AND NOT EXISTS(SELECT 1 FROM workflow_catalogue c WHERE c.project_id=f.project_id
 AND substr(c.ref,1,instr(c.ref,'@')-1)=f.family AND c.published);
ALTER TABLE workflow_catalogue DROP COLUMN presets;
-- +goose StatementBegin
CREATE TRIGGER removed_workflow_guard BEFORE INSERT ON workflow_catalogue
 WHEN (NEW.project_id,NEW.ref) IN (SELECT * FROM removed_workflow_versions) BEGIN
 SELECT RAISE(ABORT,'This version used obsolete workflow agents. Choose a new revision.');
END;
-- +goose StatementEnd

-- Retain the original owner, journal, pins, queue approvals and any
-- incomplete effects. Withdraw only undispatched commands. A claimed
-- command holds its resource for inspection, even across restart.
CREATE TABLE removed_workflow_graphs(
 digest TEXT PRIMARY KEY REFERENCES workflow_snapshots(digest) ON DELETE CASCADE
);
INSERT INTO removed_workflow_graphs SELECT digest FROM workflow_snapshots WHERE ao_removed_agents(graph);
CREATE TEMP TABLE affected_selections AS
 SELECT kind,id FROM workflow_selections WHERE snapshot IN (SELECT digest FROM removed_workflow_graphs)
 OR (coalesce(snapshot,'')='' AND (project_id,ref) IN (SELECT * FROM removed_workflow_versions));
CREATE TEMP TABLE affected_runs AS SELECT id FROM workflow_runs WHERE snapshot IN (SELECT digest FROM removed_workflow_graphs);
UPDATE workflow_commands SET superseded=1,generation=generation+1,expires=0,
 status=CASE WHEN status IN ('pending','gate') THEN 'retired' ELSE 'inspection' END
 WHERE run_id IN (SELECT id FROM affected_runs) AND status NOT IN ('settled','retired');
UPDATE workflow_runs SET active=0,blocked=1,continuation=0,deadline=0,revision=revision+1
 WHERE id IN (SELECT id FROM affected_runs) AND (active OR continuation OR deadline<>0);
ALTER TABLE workflow_owners ADD COLUMN obsolete_agents BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE workflow_owners SET obsolete_agents=1,problem='Obsolete workflow agents. Inspect outstanding deliveries and the checkout before starting new work.'
 WHERE executor='engine' AND (root IN (SELECT id FROM affected_selections WHERE kind='Task')
 OR run_id IN (SELECT id FROM affected_runs));
-- Direct Chat consumes this reservation atomically with the first turn.
-- A matching, unconsumed reservation proves the lead never received it.
UPDATE workflow_chat_openings AS p SET withdrawn=1
 WHERE withdrawn=0 AND EXISTS (
  SELECT 1 FROM workflow_owners o JOIN task_workflows t ON t.task_id=o.root AND t.epoch=p.epoch
  JOIN sessions s ON s.id=o.root AND s.session_mode='chat'
  WHERE o.root=p.root AND o.obsolete_agents AND o.request_id='' AND o.item=''
 );
UPDATE work_queue_items SET error='Obsolete workflow agents. Inspect existing work and select a new workflow version.',revision=revision+1
 WHERE state<>'completed' AND id IN (SELECT id FROM affected_selections WHERE kind='Queue item');

-- Do not infer cancellation from a missing reply or replay a queued
-- delivery. Keep the original request and any subsequent receipt.
CREATE TABLE blocked_workflow_deliveries(
 id TEXT PRIMARY KEY REFERENCES coordination_work_requests(id) ON DELETE CASCADE
);
INSERT INTO blocked_workflow_deliveries
 SELECT id FROM coordination_work_requests WHERE phase IN ('pending','dispatching') AND (
 id IN (SELECT id FROM affected_selections WHERE kind='Spawn request')
 OR id IN (SELECT 'queue-lead-'||id FROM affected_selections WHERE kind='Queue item')
 OR id IN (SELECT request_id FROM workflow_owners WHERE root IN (SELECT id FROM affected_selections WHERE kind='Task'))
 OR id IN (SELECT agent_request FROM workflow_commands WHERE run_id IN (SELECT id FROM affected_runs))
 OR id IN (SELECT effect_key FROM workflow_commands WHERE run_id IN (SELECT id FROM affected_runs)));
UPDATE coordination_work_requests SET wake_suppressed=1,wake_state='unavailable'
 WHERE id IN (SELECT id FROM blocked_workflow_deliveries);
-- Fence stale dispatch attempts at the writer too. Delayed receipts may
-- still advance a dispatching request to running or finished.
-- +goose StatementBegin
CREATE TRIGGER obsolete_workflow_dispatch BEFORE UPDATE OF phase ON coordination_work_requests
 WHEN NEW.phase='dispatching' AND NEW.id IN (SELECT id FROM blocked_workflow_deliveries) BEGIN
 SELECT RAISE(ABORT,'Obsolete workflow agents. Inspect the original delivery before starting new work.');
END;
-- +goose StatementEnd
DROP TABLE affected_runs;
DROP TABLE affected_selections;


-- +goose Down
-- Never re-enable a delivery after an uncertain handoff.
CREATE TEMP TABLE agent_downgrade_guard (count INTEGER CHECK(count=0));
INSERT INTO agent_downgrade_guard SELECT count(*) FROM blocked_workflow_deliveries;
INSERT INTO agent_downgrade_guard SELECT count(*) FROM removed_workflow_versions;
INSERT INTO agent_downgrade_guard SELECT count(*) FROM removed_workflow_graphs;
DROP TABLE agent_downgrade_guard;
DROP TABLE removed_workflow_graphs;
ALTER TABLE workflow_owners DROP COLUMN obsolete_agents;
DROP TRIGGER obsolete_workflow_dispatch;
DROP TABLE blocked_workflow_deliveries;
DROP TRIGGER removed_workflow_guard;
DROP TABLE removed_workflow_versions;
ALTER TABLE workflow_catalogue ADD COLUMN presets TEXT NOT NULL DEFAULT '[]';
