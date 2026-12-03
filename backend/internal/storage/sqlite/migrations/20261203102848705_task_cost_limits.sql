-- +goose Up
CREATE TABLE task_cost_limits (
 task_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 max_cost_usd INTEGER CHECK(max_cost_usd IS NULL OR max_cost_usd BETWEEN 0 AND 1000000000),
 reported_cost_usd REAL NOT NULL DEFAULT 0 CHECK(reported_cost_usd >= 0),
 reached BOOLEAN NOT NULL DEFAULT FALSE,
 stop_pending BOOLEAN NOT NULL DEFAULT FALSE,
 revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE harness_cost_settings (
 harness TEXT PRIMARY KEY,
 counts_towards_limit BOOLEAN NOT NULL DEFAULT TRUE
);
-- +goose StatementBegin
CREATE TRIGGER task_cost_limit_changed AFTER UPDATE ON task_cost_limits
WHEN OLD.max_cost_usd IS NOT NEW.max_cost_usd OR OLD.reported_cost_usd<>NEW.reported_cost_usd OR OLD.reached<>NEW.reached OR OLD.stop_pending<>NEW.stop_pending BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('sessionId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM sessions WHERE id=NEW.task_id;
END;
-- +goose StatementEnd
-- +goose Down
DROP TRIGGER task_cost_limit_changed;
DROP TABLE harness_cost_settings;
DROP TABLE task_cost_limits;
