-- +goose Up
-- Check the resulting row so upserts that only refresh session metadata still work.
-- +goose StatementBegin
CREATE TRIGGER session_harness_insert AFTER INSERT ON sessions
WHEN NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode', 'opencode-v2', 'deepseek-harness') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER session_harness_update AFTER UPDATE OF harness ON sessions
WHEN NEW.harness <> OLD.harness AND NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode', 'opencode-v2', 'deepseek-harness') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_usage_provider BEFORE INSERT ON review_usage_bindings
WHEN NEW.harness <> 'opencode' BEGIN
 SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

DROP INDEX task_cost_transcript;
CREATE INDEX task_cost_transcript ON model_usage_events(binding_id,estimated_cost_nanos)
 WHERE pricing_version GLOB '?*:reported' AND estimated_cost_nanos IS NOT NULL;

-- Only harnesses with transcript readers participate in collection. Cost
-- and reporting queries still read every binding.
CREATE VIEW usage_collection_harnesses AS
 SELECT 'claude-code' AS harness
 UNION ALL SELECT 'codex'
 UNION ALL SELECT 'opencode'
 UNION ALL SELECT 'deepseek-harness';

-- +goose Down
DROP VIEW usage_collection_harnesses;
DROP INDEX task_cost_transcript;
CREATE INDEX task_cost_transcript ON model_usage_events(binding_id,estimated_cost_nanos)
 WHERE estimated_cost_nanos IS NOT NULL;
DROP TRIGGER review_usage_provider;
DROP TRIGGER session_harness_update;
DROP TRIGGER session_harness_insert;
