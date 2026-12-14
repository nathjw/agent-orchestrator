-- +goose Up
-- A single daemon owns the host's state machine. Keep accepted request IDs
-- across restarts and later offers so a delayed retry cannot change policy.
CREATE TABLE daemon_updates (
    host_id TEXT PRIMARY KEY NOT NULL,
    state_json TEXT NOT NULL
);
CREATE TABLE daemon_update_requests (
    host_id TEXT NOT NULL REFERENCES daemon_updates(host_id) ON DELETE CASCADE,
    request_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    PRIMARY KEY (host_id, request_id)
);

-- +goose Down
DROP TABLE daemon_update_requests;
DROP TABLE daemon_updates;
