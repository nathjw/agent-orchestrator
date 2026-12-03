-- +goose Up
-- Review native identities must survive subsequent rounds and handle teardown.
CREATE TABLE review_usage_bindings (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 review_id TEXT NOT NULL REFERENCES review(id) ON DELETE CASCADE,
 harness TEXT NOT NULL,
 native_id TEXT NOT NULL,
 cursor INTEGER NOT NULL DEFAULT 0,
 UNIQUE(review_id,harness,native_id)
);
CREATE TABLE review_reported_cost_events (
 binding_id INTEGER NOT NULL REFERENCES review_usage_bindings(id) ON DELETE CASCADE,
 event_key TEXT NOT NULL,
 cost_nanos INTEGER NOT NULL CHECK(cost_nanos>=0),
 PRIMARY KEY(binding_id,event_key)
);
INSERT INTO review_usage_bindings(review_id,harness,native_id)
 SELECT id,harness,agent_session_id FROM review
 WHERE interface_mode<>'chat' AND agent_session_id<>'' AND harness IN ('opencode','grok');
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
-- +goose Down
DROP TRIGGER review_usage_identity_update;
DROP TRIGGER review_usage_identity_insert;
DROP TABLE review_reported_cost_events;
DROP TABLE review_usage_bindings;
