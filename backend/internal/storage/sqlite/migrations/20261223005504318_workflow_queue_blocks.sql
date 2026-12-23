-- +goose Up
-- Retry clears the queue diagnostic. Retain the receiver's acknowledgement
-- for the same lifetime as the immutable command that requested the block.
CREATE TABLE workflow_queue_blocks (
 effect_key TEXT PRIMARY KEY REFERENCES workflow_commands(effect_key) ON DELETE CASCADE,
 item TEXT NOT NULL, revision INTEGER NOT NULL
);

-- +goose Down
DROP TABLE workflow_queue_blocks;
