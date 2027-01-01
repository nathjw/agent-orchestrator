-- +goose Up
-- Capture baseline membership at ingestion. Finalizing even a baseline
-- advances a checkpoint, so it must go through the bounded decision pass.
ALTER TABLE automation_checks ADD COLUMN baseline BOOLEAN NOT NULL DEFAULT FALSE;

-- Retain only public creation metadata and lineage until the internal
-- reader commits its cursor. History and even the definition may disappear
-- meanwhile. There is deliberately no cascading FK to either.
CREATE TABLE automation_run_creations (
    sequence INTEGER PRIMARY KEY,
    id TEXT NOT NULL,
    automation_id TEXT NOT NULL,
    source TEXT NOT NULL,
    origin TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL
);

-- Preserve outstanding pages for streams that already have a cursor.
INSERT INTO automation_run_creations
SELECT r.sequence, r.id, r.automation_id,
    CASE WHEN r.source='scheduled' AND r.event_input<>'' THEN 'event' ELSE r.source END,
    COALESCE(json_extract(NULLIF(r.event_input,''),'$.origin'),'[]'), r.created_at
FROM automation_runs r JOIN automation_sources s ON s.stream='ao.run.created@host'
WHERE s.cursor<>'' AND r.sequence>CAST(s.cursor AS INTEGER);

-- +goose StatementBegin
CREATE TRIGGER automation_run_created AFTER INSERT ON automation_runs
WHEN EXISTS (SELECT 1 FROM automation_subscriptions WHERE stream='ao.run.created@host') BEGIN
    INSERT INTO automation_run_creations
    VALUES(NEW.sequence, NEW.id, NEW.automation_id,
        CASE WHEN NEW.source='scheduled' AND NEW.event_input<>'' THEN 'event' ELSE NEW.source END,
        COALESCE(json_extract(NULLIF(NEW.event_input,''),'$.origin'),'[]'), NEW.created_at);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_run_observed AFTER UPDATE OF cursor ON automation_sources
WHEN NEW.stream='ao.run.created@host' AND NEW.cursor<>OLD.cursor BEGIN
    DELETE FROM automation_run_creations WHERE sequence<=CAST(NEW.cursor AS INTEGER);
END;
-- +goose StatementEnd

-- +goose Down
-- Refuse to lose unobserved creations or dispatch baseline events on rollback.
CREATE TABLE automation_delivery_guard (n INTEGER CHECK(n=0));
INSERT INTO automation_delivery_guard SELECT count(*) FROM automation_run_creations;
INSERT INTO automation_delivery_guard SELECT count(*) FROM automation_checks WHERE baseline AND reason='';
DROP TABLE automation_delivery_guard;
DROP TRIGGER automation_run_observed;
DROP TRIGGER automation_run_created;
DROP TABLE automation_run_creations;
ALTER TABLE automation_checks DROP COLUMN baseline;
