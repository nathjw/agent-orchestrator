-- +goose Up
DROP TABLE invocation_cleanup;

-- +goose Down
CREATE TABLE invocation_cleanup (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE RESTRICT,
    run_id TEXT NOT NULL UNIQUE,
    project_id TEXT NOT NULL,
    session_created_at TIMESTAMP NOT NULL,
    session_generation INTEGER NOT NULL,
    workspace_path TEXT NOT NULL,
    repository_pins TEXT NOT NULL
);
