-- +goose Up
-- A receipt lookup can advance generation, but never the generation which
-- authorised delivery. An assignment can have at most one successor.
ALTER TABLE workflow_commands ADD COLUMN agent_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_commands ADD COLUMN agent_previous TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX workflow_agent_successor ON workflow_commands(agent_previous) WHERE agent_previous<>'';

-- Discard obsolete prompt bodies only where no delivery started. Retain
-- the request IDs as tombstones and let the usual receipt path settle them.
-- Never declare a dispatch or a running writer stopped on upgrade.
UPDATE coordination_work_requests SET phase='finished',outcome='cancelled',
 completed_at=CURRENT_TIMESTAMP,updated_at=CURRENT_TIMESTAMP,payload_json='{}',
 error_message='Workflow assignment protocol changed before delivery'
 WHERE id IN (SELECT agent_request FROM workflow_commands WHERE agent_request<>'')
 AND phase='pending' AND dispatch_started_at IS NULL AND accepted_at IS NULL
 AND target_session_id='' AND wake_suppressed=1;

-- +goose Down
DROP INDEX workflow_agent_successor;
ALTER TABLE workflow_commands DROP COLUMN agent_previous;
ALTER TABLE workflow_commands DROP COLUMN agent_generation;
