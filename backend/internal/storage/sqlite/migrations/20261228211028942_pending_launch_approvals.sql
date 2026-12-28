-- +goose Up
-- The policy itself is already pinned in sessions and conversation settings.
-- Only reviewed openings need to refuse provider fallback before first dispatch.
CREATE TABLE pending_launch_approvals (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    harness TEXT NOT NULL
);

-- +goose Down
DROP TABLE pending_launch_approvals;
