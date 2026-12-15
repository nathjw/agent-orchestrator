-- +goose Up
-- Look up eligible provider measurements from the selected owners, even
-- when most of the host's usage consists of estimates.
CREATE INDEX task_cost_chat ON conversation_usage_samples(owner_kind,owner_id)
 WHERE cost_reported=1 AND currency='USD' AND cost IS NOT NULL;
CREATE INDEX task_cost_transcript ON model_usage_events(binding_id,estimated_cost_nanos)
 WHERE pricing_version IN ('opencode:reported','grok:reported') AND estimated_cost_nanos IS NOT NULL;

-- Harness settings apply to every project on this host.
-- +goose StatementBegin
CREATE TRIGGER harness_cost_insert AFTER INSERT ON harness_cost_settings BEGIN
 INSERT INTO change_log(event_type,payload,created_at)
 VALUES('session_updated',json_object('harnessCostsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER harness_cost_update AFTER UPDATE OF counts_towards_limit ON harness_cost_settings
WHEN OLD.counts_towards_limit<>NEW.counts_towards_limit BEGIN
 INSERT INTO change_log(event_type,payload,created_at)
 VALUES('session_updated',json_object('harnessCostsChanged',json('true')),datetime('now'));
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER harness_cost_update;
DROP TRIGGER harness_cost_insert;
DROP INDEX task_cost_transcript;
DROP INDEX task_cost_chat;
