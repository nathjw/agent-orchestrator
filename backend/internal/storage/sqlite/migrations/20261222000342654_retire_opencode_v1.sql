-- +goose Up
DROP VIEW usage_collection_harnesses;
DROP TRIGGER session_harness_insert;
DROP TRIGGER session_harness_update;
DROP TRIGGER review_usage_identity_insert;
DROP TRIGGER review_usage_identity_update;
DROP TRIGGER review_usage_provider;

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

-- +goose Down
DROP VIEW usage_collection_harnesses;
DROP TRIGGER session_harness_insert;
DROP TRIGGER session_harness_update;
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

CREATE VIEW usage_collection_harnesses AS
 SELECT 'claude-code' AS harness
 UNION ALL SELECT 'codex'
 UNION ALL SELECT 'opencode'
 UNION ALL SELECT 'deepseek-harness';

-- +goose StatementBegin
CREATE TRIGGER review_usage_provider BEFORE INSERT ON review_usage_bindings
WHEN NEW.harness <> 'opencode' BEGIN
 SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER review_usage_identity_insert AFTER INSERT ON review
WHEN NEW.interface_mode<>'chat' AND NEW.agent_session_id<>'' AND NEW.harness IN ('opencode','grok') BEGIN
 INSERT OR IGNORE INTO review_usage_bindings(review_id,harness,native_id) VALUES(NEW.id,NEW.harness,NEW.agent_session_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER review_usage_identity_update AFTER UPDATE OF agent_session_id,harness,interface_mode ON review
WHEN NEW.interface_mode<>'chat' AND NEW.agent_session_id<>'' AND NEW.harness IN ('opencode','grok') BEGIN
 INSERT OR IGNORE INTO review_usage_bindings(review_id,harness,native_id) VALUES(NEW.id,NEW.harness,NEW.agent_session_id);
END;
-- +goose StatementEnd
