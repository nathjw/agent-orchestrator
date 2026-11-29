-- +goose Up
CREATE TABLE work_queue_draft_mutations (
    item_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('edit','delete')),
    actor_session_id TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    PRIMARY KEY (item_id, revision, action)
);

-- +goose Down
DROP TABLE work_queue_draft_mutations;
