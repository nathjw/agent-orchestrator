-- +goose Up
CREATE TABLE task_reviewer_settings (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    settings_json TEXT NOT NULL
);

-- +goose StatementBegin
CREATE TRIGGER task_reviewer_settings_insert AFTER INSERT ON task_reviewer_settings
BEGIN
    INSERT INTO change_log(project_id, session_id, event_type, payload, created_at)
    SELECT project_id, id, 'session_updated', json_object('id', id), datetime('now') FROM sessions WHERE id = NEW.session_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER task_reviewer_settings_update AFTER UPDATE ON task_reviewer_settings
BEGIN
    INSERT INTO change_log(project_id, session_id, event_type, payload, created_at)
    SELECT project_id, id, 'session_updated', json_object('id', id), datetime('now') FROM sessions WHERE id = NEW.session_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TABLE task_reviewer_settings;
