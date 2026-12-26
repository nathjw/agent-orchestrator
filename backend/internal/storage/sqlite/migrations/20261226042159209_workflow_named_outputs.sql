-- +goose Up
-- Only the root Planning adapter ever guessed an output. An unselected
-- multi-file definition and all its nested callers remain valid.
CREATE TEMP TABLE guessed_outputs AS
 WITH wrappers AS (
  SELECT digest,json_extract(graph,'$.Sources."ao.output@1"') AS doc
  FROM workflow_snapshots
  WHERE CASE WHEN json_valid(graph) THEN json_extract(graph,'$.Registry.OutputOwner')<>'' END
 )
 SELECT digest FROM wrappers
 WHERE CASE WHEN json_valid(doc) THEN json_type(doc,'$.deliverable') IS NULL
 AND (SELECT count(*) FROM json_each(doc,'$.outputs') WHERE value='Artifact')>1 END;
CREATE TEMP TABLE guessed_selections AS
 SELECT kind,id FROM workflow_selections WHERE snapshot IN (SELECT digest FROM guessed_outputs);
CREATE TEMP TABLE guessed_runs AS
 SELECT id FROM workflow_runs WHERE snapshot IN (SELECT digest FROM guessed_outputs);

-- Keep the brief, attachments, exact callable revision and dependencies.
-- A new task selection must pass preflight before a pending item can run.
UPDATE work_queue_items SET draft=1,settings_json=json_remove(settings_json,'$.workflowSnapshot'),
 error='Choose the file to present in a new workflow version.',revision=revision+1
 WHERE state='pending' AND id IN (SELECT id FROM guessed_selections WHERE kind='Queue item');
UPDATE projects SET config=json_remove(config,'$.workQueueDefaults.workflowSnapshot')
 WHERE id IN (SELECT id FROM guessed_selections WHERE kind='Project defaults');

-- Reuse the ownership and dispatch fences for admitted work. Never free a
-- lane, invent a cancellation or drop a potentially outstanding writer.
UPDATE work_queue_items SET obsolete_agents=1,revision=revision+1,
 phase=CASE WHEN phase='starting' THEN 'blocked' ELSE phase END,
 error=CASE WHEN state='completed' THEN error ELSE 'Inspect the existing delivery. Choose the file to present in a new workflow version.' END
 WHERE state<>'pending' AND id IN (SELECT id FROM guessed_selections WHERE kind='Queue item');
UPDATE workflow_owners SET obsolete_agents=1,
 problem='No file was explicitly selected for acceptance. Inspect outstanding deliveries before starting new work.'
 WHERE executor='engine' AND snapshot IN (SELECT digest FROM guessed_outputs);
UPDATE workflow_chat_openings SET withdrawn=1
 WHERE root IN (SELECT root FROM workflow_owners WHERE snapshot IN (SELECT digest FROM guessed_outputs)
 AND request_id='' AND item='' AND obsolete_agents);
UPDATE coordination_work_requests SET wake_suppressed=1,wake_state='unavailable',
 blocked_reason='No file was explicitly selected for acceptance. Inspect the original delivery.'
 WHERE phase IN ('pending','dispatching','running') AND (
 id IN (SELECT id FROM guessed_selections WHERE kind='Spawn request')
 OR id IN (SELECT 'queue-lead-'||id FROM guessed_selections WHERE kind='Queue item')
 OR id IN (SELECT request_id FROM workflow_owners WHERE snapshot IN (SELECT digest FROM guessed_outputs))
 OR id IN (SELECT agent_request FROM workflow_commands WHERE run_id IN (SELECT id FROM guessed_runs))
 OR id IN (SELECT effect_key FROM workflow_commands WHERE run_id IN (SELECT id FROM guessed_runs)));
UPDATE workflow_commands SET superseded=1,generation=generation+1,expires=0,
 status=CASE WHEN status IN ('pending','gate') THEN 'retired' ELSE 'inspection' END
 WHERE run_id IN (SELECT id FROM guessed_runs) AND status NOT IN ('settled','retired');
UPDATE workflow_runs SET active=0,blocked=1,continuation=0,deadline=0,revision=revision+1
 WHERE id IN (SELECT id FROM guessed_runs);

-- Delete detached state. Retain only pinned evidence for existing owners
-- and uncertain deliveries, as in the workflow agent cutover.
DELETE FROM workflow_runs WHERE id IN (SELECT id FROM guessed_runs)
 AND id NOT IN (SELECT run_id FROM workflow_owners)
 AND id NOT IN (SELECT run_id FROM workflow_commands WHERE status='inspection');
DELETE FROM workflow_snapshots WHERE digest IN (SELECT digest FROM guessed_outputs)
 AND digest NOT IN (SELECT snapshot FROM workflow_selections WHERE snapshot IS NOT NULL);
INSERT OR IGNORE INTO removed_workflow_graphs SELECT digest FROM workflow_snapshots
 WHERE digest IN (SELECT digest FROM guessed_outputs);
DROP TABLE guessed_runs;
DROP TABLE guessed_selections;
DROP TABLE guessed_outputs;

-- +goose Down
-- Removed guesses cannot be reconstructed.
SELECT 1;
