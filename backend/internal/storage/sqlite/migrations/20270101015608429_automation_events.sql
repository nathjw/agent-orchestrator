-- +goose Up
ALTER TABLE automations ADD COLUMN event_trigger TEXT NOT NULL DEFAULT ''
    CHECK (event_trigger='' OR (target IN ('standalone','worktree') AND rrule_text='' AND json_valid(event_trigger)));
ALTER TABLE automation_versions ADD COLUMN event_trigger TEXT NOT NULL DEFAULT '';
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope, event_trigger
FROM automations;

-- Internally both timers and events are automatic (source='scheduled') for
-- the existing hold, reservation and dispatch guards. Only timers dedupe by time.
ALTER TABLE automation_runs ADD COLUMN event_input TEXT NOT NULL DEFAULT '';
DROP INDEX automation_timer;
CREATE UNIQUE INDEX automation_timer ON automation_runs(automation_id, scheduled_for)
    WHERE source='scheduled' AND event_input='';

CREATE UNIQUE INDEX automation_event_occurrence ON automation_runs(automation_id,
    json_extract(event_input,'$.source'),json_extract(event_input,'$.scope'),json_extract(event_input,'$.id'))
    WHERE source='scheduled' AND event_input<>'';

CREATE TABLE automation_sources (
    stream TEXT PRIMARY KEY,
    generation INTEGER NOT NULL DEFAULT 1,
    cursor TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMP,
    succeeded_at TIMESTAMP,
    failure TEXT NOT NULL DEFAULT '',
    gaps INTEGER NOT NULL DEFAULT 0,
    more BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE automation_subscriptions (
    automation_id TEXT PRIMARY KEY REFERENCES automations(id) ON DELETE CASCADE,
    stream TEXT NOT NULL REFERENCES automation_sources(stream),
    baseline BOOLEAN NOT NULL DEFAULT TRUE,
    checkpoint INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX automation_subscribers ON automation_subscriptions(stream);
-- Fence a poll already in flight when a subscription joins or resumes.
-- +goose StatementBegin
CREATE TRIGGER automation_subscribe AFTER INSERT ON automation_versions
WHEN NEW.event_trigger<>'' AND NEW.enabled BEGIN
    INSERT INTO automation_sources(stream)
    VALUES(json_extract(NEW.event_trigger,'$.source') || '@' || json_extract(NEW.event_trigger,'$.scope'))
    ON CONFLICT(stream) DO UPDATE SET generation=generation+1;
    INSERT INTO automation_subscriptions(automation_id,stream)
    VALUES(NEW.automation_id,json_extract(NEW.event_trigger,'$.source') || '@' || json_extract(NEW.event_trigger,'$.scope'))
    ON CONFLICT(automation_id) DO UPDATE SET stream=excluded.stream, baseline=TRUE
    WHERE stream<>excluded.stream;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER automation_unsubscribe AFTER INSERT ON automation_versions
WHEN NEW.event_trigger='' OR NOT NEW.enabled BEGIN
    DELETE FROM automation_subscriptions WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd

CREATE TABLE automation_events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    stream TEXT NOT NULL REFERENCES automation_sources(stream),
    identity TEXT NOT NULL,
    payload TEXT NOT NULL,
    UNIQUE(stream,identity)
);
-- Each row is a durable obligation to evaluate one event against the
-- subscription revision present at ingestion. A replay cannot recreate it.
CREATE TABLE automation_checks (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    event_seq INTEGER NOT NULL REFERENCES automation_events(seq),
    reason TEXT NOT NULL DEFAULT '',
    run_id TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMP NOT NULL,
    UNIQUE(automation_id,event_seq)
);
CREATE INDEX automation_unchecked ON automation_checks(seq) WHERE reason='';
CREATE INDEX automation_check_history ON automation_checks(automation_id,seq DESC);

-- +goose Down
CREATE TABLE event_rollback_guard (n INTEGER CHECK(n=0));
INSERT INTO event_rollback_guard SELECT count(*) FROM automation_versions WHERE event_trigger<>'';
DROP TABLE event_rollback_guard;
DROP TRIGGER automation_subscribe;
DROP TRIGGER automation_unsubscribe;
DROP TABLE automation_checks;
DROP TABLE automation_events;
DROP TABLE automation_subscriptions;
DROP TABLE automation_sources;
DROP INDEX automation_event_occurrence;
DROP INDEX automation_timer;
ALTER TABLE automation_runs DROP COLUMN event_input;
CREATE UNIQUE INDEX automation_timer ON automation_runs(automation_id, scheduled_for) WHERE source='scheduled';
DROP VIEW automation_config;
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, COALESCE(project_id,'') AS project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at, account_id, target, approval_mode, use_memories, memory_scope
FROM automations;
ALTER TABLE automation_versions DROP COLUMN event_trigger;
ALTER TABLE automations DROP COLUMN event_trigger;
