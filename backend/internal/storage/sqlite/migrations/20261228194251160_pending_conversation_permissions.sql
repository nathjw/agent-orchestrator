-- +goose Up
-- A live provider can survive a crash between accepting a permission
-- change and AO confirming it. Never store the attempted grant here.
CREATE TABLE conversation_pending_permissions (
    conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    harness TEXT NOT NULL,
    PRIMARY KEY (conversation_id, harness)
);

-- +goose Down
DROP TABLE conversation_pending_permissions;
