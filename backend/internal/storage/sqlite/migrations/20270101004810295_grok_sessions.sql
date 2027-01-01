-- +goose Up
DROP VIEW usage_collection_harnesses;
DROP TRIGGER session_harness_insert;
DROP TRIGGER session_harness_update;

-- +goose StatementBegin
CREATE TRIGGER session_harness_insert AFTER INSERT ON sessions
WHEN NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode-v2', 'deepseek-harness', 'grok') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER session_harness_update AFTER UPDATE OF harness ON sessions
WHEN NEW.harness <> OLD.harness AND NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode-v2', 'deepseek-harness', 'grok') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd

CREATE VIEW usage_collection_harnesses AS
 SELECT 'claude-code' AS harness
 UNION ALL SELECT 'codex'
 UNION ALL SELECT 'deepseek-harness'
 UNION ALL SELECT 'grok';

-- +goose Down
DROP VIEW usage_collection_harnesses;
DROP TRIGGER session_harness_insert;
DROP TRIGGER session_harness_update;

-- +goose StatementBegin
CREATE TRIGGER session_harness_insert AFTER INSERT ON sessions
WHEN NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode-v2', 'deepseek-harness') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER session_harness_update AFTER UPDATE OF harness ON sessions
WHEN NEW.harness <> OLD.harness AND NEW.harness NOT IN ('', 'claude-code', 'codex', 'opencode-v2', 'deepseek-harness') BEGIN
 SELECT RAISE(ABORT, 'unsupported session harness');
END;
-- +goose StatementEnd

CREATE VIEW usage_collection_harnesses AS
 SELECT 'claude-code' AS harness
 UNION ALL SELECT 'codex'
 UNION ALL SELECT 'deepseek-harness';
