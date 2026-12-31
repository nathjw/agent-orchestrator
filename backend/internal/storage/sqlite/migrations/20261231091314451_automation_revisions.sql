-- +goose Up
ALTER TABLE automations ADD COLUMN revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0);
-- An occurrence predating this migration has no known configuration revision.
ALTER TABLE automation_runs ADD COLUMN revision INTEGER CHECK (revision > 0);

CREATE TABLE automation_versions (
    automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    project_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    prompt TEXT NOT NULL,
    kind TEXT NOT NULL,
    harness TEXT NOT NULL,
    model TEXT NOT NULL,
    mode TEXT NOT NULL,
    effort TEXT NOT NULL,
    template_id TEXT NOT NULL,
    use_case TEXT NOT NULL,
    rrule_text TEXT NOT NULL,
    timezone TEXT NOT NULL,
    enabled BOOLEAN NOT NULL,
    saved_at TIMESTAMP NOT NULL,
    PRIMARY KEY (automation_id, revision)
) WITHOUT ROWID;

-- Share the same configuration projection for upgrade, creation and edits.
CREATE VIEW automation_config AS
SELECT id AS automation_id, revision, project_id, display_name, prompt, kind,
       harness, model, mode, effort, template_id, use_case, rrule_text, timezone,
       enabled, updated_at AS saved_at
FROM automations;

INSERT INTO automation_versions SELECT * FROM automation_config;

-- +goose StatementBegin
CREATE TRIGGER automation_version_insert AFTER INSERT ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_version_update AFTER UPDATE OF revision ON automations BEGIN
    INSERT INTO automation_versions SELECT * FROM automation_config WHERE automation_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER automation_version_immutable BEFORE UPDATE ON automation_versions BEGIN
    SELECT RAISE(ABORT, 'automation versions are immutable');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER automation_version_immutable;
DROP TRIGGER automation_version_update;
DROP TRIGGER automation_version_insert;
DROP VIEW automation_config;
DROP TABLE automation_versions;
ALTER TABLE automation_runs DROP COLUMN revision;
ALTER TABLE automations DROP COLUMN revision;
