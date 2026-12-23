-- +goose Up
-- Follow-ups can arrive before the worktree exists. This reservation is
-- only a queue position. It grants no permission to deliver the brief.
CREATE TABLE workflow_chat_openings (
 root TEXT PRIMARY KEY REFERENCES workflow_owners(root) ON DELETE CASCADE,
 epoch INTEGER NOT NULL, sender TEXT NOT NULL, reserved_at DATETIME NOT NULL
);

-- +goose Down
DROP TABLE workflow_chat_openings;
