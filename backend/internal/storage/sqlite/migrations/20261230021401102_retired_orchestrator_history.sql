-- +goose Up
-- A reset changes the owner of the project transcript. Retain just the old
-- read boundary. Conversation contents and write ownership stay in one place.
CREATE TABLE retired_orchestrator_history (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    branch_id TEXT NOT NULL,
    after_sequence INTEGER NOT NULL,
    latest_sequence INTEGER NOT NULL
);

-- +goose Down
DROP TABLE retired_orchestrator_history;
