-- +goose Up
-- Work state is a request's durable execution history, never session display state.
-- Identities are retained when sessions are explicitly deleted so callers can
-- still inspect why work/callback delivery could not finish.
CREATE TABLE coordination_work_requests (
    id TEXT PRIMARY KEY,
    request_hash TEXT NOT NULL,
    caller_session_id TEXT NOT NULL,
    operation TEXT NOT NULL CHECK (operation IN ('spawn', 'send', 'steer')),
    payload_json TEXT NOT NULL,
    target_session_id TEXT NOT NULL DEFAULT '',
    target_mode TEXT NOT NULL DEFAULT '',
    phase TEXT NOT NULL DEFAULT 'pending' CHECK (phase IN ('pending', 'dispatching', 'running', 'finished')),
    target_turn_id TEXT NOT NULL DEFAULT '',
    target_launch_id TEXT NOT NULL DEFAULT '',
    target_native_id TEXT NOT NULL DEFAULT '',
    target_provider_turn_id TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'completed', 'failed', 'interrupted', 'cancelled', 'delivery_unknown')),
    result_excerpt TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    wake_state TEXT NOT NULL DEFAULT 'pending' CHECK (wake_state IN ('pending', 'dispatching', 'accepted', 'unavailable', 'delivery_unknown')),
    wake_error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    accepted_at DATETIME,
    completed_at DATETIME,
    wake_accepted_at DATETIME,
    CHECK ((phase = 'finished') = (outcome <> '')),
    CHECK ((phase = 'finished') = (completed_at IS NOT NULL))
);
CREATE INDEX coordination_work_pending ON coordination_work_requests(phase, created_at, id)
    WHERE phase <> 'finished' OR wake_state IN ('pending', 'dispatching');
CREATE INDEX coordination_work_caller ON coordination_work_requests(caller_session_id, created_at, id);
CREATE INDEX coordination_work_native ON coordination_work_requests(target_session_id, target_launch_id)
    WHERE phase IN ('dispatching', 'running');

CREATE TABLE coordination_native_protocols (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    runtime_launch_id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version = 1),
    observed_at DATETIME NOT NULL,
    PRIMARY KEY (session_id, runtime_launch_id)
);

-- +goose Down
DROP TABLE coordination_native_protocols;
DROP TABLE coordination_work_requests;
