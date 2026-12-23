-- +goose Up
-- Reserved once before inference. A missing reply is never permission to send again.
CREATE TABLE workflow_reader_receipts (
 effect_key TEXT PRIMARY KEY REFERENCES workflow_commands(effect_key) ON DELETE CASCADE,
 binding TEXT NOT NULL, pass TEXT NOT NULL, harness TEXT NOT NULL, model TEXT NOT NULL,
 reply BLOB, input_tokens INTEGER, output_tokens INTEGER, cost_usd REAL CHECK(cost_usd>=0)
);

-- +goose StatementBegin
CREATE TRIGGER workflow_reader_reported AFTER UPDATE ON workflow_reader_receipts BEGIN
 INSERT INTO change_log(project_id, session_id, event_type, payload, created_at)
 SELECT s.project_id,s.id,'session_updated',json_object('workflowRun',r.id),
 strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM workflow_commands c
 JOIN workflow_runs r ON c.run_id=r.id JOIN sessions s ON r.root=s.id
 WHERE c.effect_key=NEW.effect_key;
END;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS workflow_reader_receipts;
