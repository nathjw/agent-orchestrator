-- +goose Up
CREATE TABLE workflow_rechecks (
 run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 effect_key TEXT NOT NULL REFERENCES workflow_commands(effect_key) ON DELETE CASCADE,
 evidence TEXT NOT NULL,
 actor TEXT NOT NULL,
 requested_at INTEGER NOT NULL,
 PRIMARY KEY(run_id, request_id)
);

-- +goose Down
DROP TABLE workflow_rechecks;
