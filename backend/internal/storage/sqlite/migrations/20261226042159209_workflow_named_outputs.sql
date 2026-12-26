-- +goose Up
-- Retire ambiguous and non-finite wrappers and authored presentations.
-- An unselected multi-file definition remains callable.
CREATE TEMP TABLE incompatible_outputs AS
 SELECT digest FROM workflow_snapshots WHERE ao_obsolete_presentation(graph);
CREATE TEMP TABLE incompatible_selections AS
 SELECT kind,id FROM workflow_selections WHERE snapshot IN (SELECT digest FROM incompatible_outputs);
CREATE TEMP TABLE incompatible_runs AS
 SELECT id FROM workflow_runs WHERE snapshot IN (SELECT digest FROM incompatible_outputs);

-- Keep the brief, attachments, exact callable revision and dependencies.
-- A new task selection must pass preflight before a pending item can run.
UPDATE work_queue_items SET draft=1,settings_json=json_remove(settings_json,'$.workflowSnapshot'),
 error='Choose a new workflow version with a valid file for acceptance.',revision=revision+1
 WHERE state='pending' AND id IN (SELECT id FROM incompatible_selections WHERE kind='Queue item');
UPDATE projects SET config=json_remove(config,'$.workQueueDefaults.workflowSnapshot')
 WHERE id IN (SELECT id FROM incompatible_selections WHERE kind='Project defaults');

-- Reuse the ownership and dispatch fences for admitted work. Never free a
-- lane, invent a cancellation or drop a potentially outstanding writer.
UPDATE work_queue_items SET obsolete_agents=1,revision=revision+1,
 phase=CASE WHEN phase='starting' THEN 'blocked' ELSE phase END,
 error=CASE WHEN state='completed' THEN error ELSE 'Inspect the existing delivery. Choose a new workflow version with a valid file for acceptance.' END
 WHERE state<>'pending' AND id IN (SELECT id FROM incompatible_selections WHERE kind='Queue item');
UPDATE workflow_owners SET obsolete_agents=1,
 problem='This workflow used an obsolete presentation. Inspect outstanding deliveries before starting new work.'
 WHERE executor='engine' AND snapshot IN (SELECT digest FROM incompatible_outputs);
UPDATE workflow_chat_openings SET withdrawn=1
 WHERE root IN (SELECT root FROM workflow_owners WHERE snapshot IN (SELECT digest FROM incompatible_outputs)
 AND request_id='' AND item='' AND obsolete_agents);
UPDATE coordination_work_requests SET wake_suppressed=1,wake_state='unavailable',
 blocked_reason='This workflow used an obsolete presentation. Inspect the original delivery.'
 WHERE phase IN ('pending','dispatching','running') AND (
 id IN (SELECT id FROM incompatible_selections WHERE kind='Spawn request')
 OR id IN (SELECT 'queue-lead-'||id FROM incompatible_selections WHERE kind='Queue item')
 -- A continuation can already be saved when the process stops. Include
 -- both linked replacements and standalone queue-owned follow-up inputs.
 OR id IN (SELECT original_request_id FROM work_queue_continuations
           WHERE item_id IN (SELECT id FROM incompatible_selections WHERE kind='Queue item'))
 OR id IN (SELECT replacement_request_id FROM work_queue_continuations
           WHERE item_id IN (SELECT id FROM incompatible_selections WHERE kind='Queue item'))
 OR (CASE WHEN json_valid(message_metadata_json) THEN
    json_extract(message_metadata_json,'$.sourceKind')='queue_notice'
    AND json_extract(message_metadata_json,'$.intent')='workflow_followup'
    AND json_extract(message_metadata_json,'$.workItemId') IN (SELECT id FROM incompatible_selections WHERE kind='Queue item') END)
 OR id IN (SELECT request_id FROM workflow_owners WHERE snapshot IN (SELECT digest FROM incompatible_outputs))
 OR id IN (SELECT agent_request FROM workflow_commands WHERE run_id IN (SELECT id FROM incompatible_runs))
 OR id IN (SELECT effect_key FROM workflow_commands WHERE run_id IN (SELECT id FROM incompatible_runs)));
UPDATE workflow_commands SET superseded=1,generation=generation+1,expires=0,
 status=CASE WHEN status IN ('pending','gate') THEN 'retired' ELSE 'inspection' END
 WHERE run_id IN (SELECT id FROM incompatible_runs) AND status NOT IN ('settled','retired');
-- Closed, settled tasks must remain archivable. Inspection commands
-- independently hold closure until the original delivery is accounted for.
UPDATE workflow_runs SET active=0,blocked=1,continuation=0,deadline=0,revision=revision+1
 WHERE id IN (SELECT id FROM incompatible_runs) AND (active OR continuation OR deadline<>0);

-- Delete detached state. Retain only pinned evidence for existing owners
-- and uncertain deliveries, as in the workflow agent cutover.
DELETE FROM workflow_runs WHERE id IN (SELECT id FROM incompatible_runs)
 AND id NOT IN (SELECT run_id FROM workflow_owners)
 AND id NOT IN (SELECT run_id FROM workflow_commands WHERE status='inspection');
DELETE FROM workflow_snapshots WHERE digest IN (SELECT digest FROM incompatible_outputs)
 AND digest NOT IN (SELECT snapshot FROM workflow_selections WHERE snapshot IS NOT NULL);
INSERT OR IGNORE INTO removed_workflow_graphs SELECT digest FROM workflow_snapshots
 WHERE digest IN (SELECT digest FROM incompatible_outputs);
DROP TABLE incompatible_runs;
DROP TABLE incompatible_selections;
DROP TABLE incompatible_outputs;

-- +goose Down
-- Removed approvals cannot be reconstructed.
SELECT 1;
