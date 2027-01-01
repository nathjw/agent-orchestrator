-- +goose Up
ALTER TABLE automation_sources ADD COLUMN next_poll_at TIMESTAMP;
ALTER TABLE automation_sources ADD COLUMN failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE automation_sources ADD COLUMN resync_required BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX automation_event_history ON automation_events(stream, seq DESC);
CREATE INDEX automation_event_checks ON automation_checks(event_seq);

-- +goose Down
DROP INDEX automation_event_checks;
DROP INDEX automation_event_history;
ALTER TABLE automation_sources DROP COLUMN resync_required;
ALTER TABLE automation_sources DROP COLUMN failures;
ALTER TABLE automation_sources DROP COLUMN next_poll_at;
