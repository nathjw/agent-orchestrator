-- +goose Up
CREATE TABLE cooperative_pauses (
    id TEXT PRIMARY KEY,
    caller_session_id TEXT NOT NULL,
    target_session_id TEXT NOT NULL,
    checkpoint TEXT NOT NULL,
    reason TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('requested', 'acknowledged', 'paused', 'resuming', 'resumed', 'cancelled')),
    acknowledged_turn_id TEXT NOT NULL DEFAULT '',
    resume_delivery_id TEXT NOT NULL,
    published_state TEXT NOT NULL DEFAULT '',
    resume_message TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE UNIQUE INDEX cooperative_pause_active_target ON cooperative_pauses(target_session_id)
WHERE state NOT IN ('resumed', 'cancelled');
CREATE INDEX cooperative_pause_recovery ON cooperative_pauses(updated_at, id)
WHERE state NOT IN ('resumed', 'cancelled') OR published_state <> state;
-- +goose StatementBegin
CREATE TRIGGER cooperative_pauses_insert AFTER INSERT ON cooperative_pauses BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload)
    SELECT project_id, id, 'session_updated', json_object('id', id, 'sessionId', id) FROM sessions WHERE id = NEW.target_session_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER cooperative_pauses_update AFTER UPDATE ON cooperative_pauses BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload)
    SELECT project_id, id, 'session_updated', json_object('id', id, 'sessionId', id) FROM sessions WHERE id = NEW.target_session_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER cooperative_pauses_update;
DROP TRIGGER cooperative_pauses_insert;
DROP TABLE cooperative_pauses;
