-- +goose Up
-- Persist the provider response separately from PR lifecycle writes. Neither
-- reassignment nor deleting the owning task can change a layer's lineage.
CREATE TABLE ao_merge_actions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    attempt TEXT NOT NULL,
    repository TEXT NOT NULL,
    number INTEGER NOT NULL,
    pr_url TEXT NOT NULL,
    head TEXT NOT NULL,
    target_branch TEXT NOT NULL,
    branch_digest TEXT NOT NULL,
    title TEXT NOT NULL,
    action TEXT NOT NULL,
    layer INTEGER NOT NULL,
    automation_origin BOOLEAN NOT NULL,
    started_at TIMESTAMP NOT NULL,
    response TEXT NOT NULL DEFAULT 'intent' CHECK(response IN ('intent','failed','unknown','merged')),
    confirmation INTEGER NOT NULL DEFAULT 0,
    receipt_commit TEXT NOT NULL DEFAULT '',
    receipt_at TIMESTAMP,
    merged_at_provider TIMESTAMP,
    retry_at INTEGER NOT NULL DEFAULT 0,
    reads INTEGER NOT NULL DEFAULT 0,
    merge_commit TEXT NOT NULL DEFAULT '',
    UNIQUE(attempt,number)
);
CREATE INDEX ao_merge_confirmations ON ao_merge_actions(confirmation);
CREATE INDEX ao_merge_incomplete ON ao_merge_actions(retry_at,id)
    WHERE merge_commit='' AND response='merged';

-- Append only. A missing response can never be upgraded by observing a PR.
CREATE TABLE ao_merge_events (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    action_id INTEGER NOT NULL REFERENCES ao_merge_actions(id),
    repository TEXT NOT NULL,
    number INTEGER NOT NULL,
    merge_commit TEXT NOT NULL,
    occurred_at TIMESTAMP NOT NULL,
    UNIQUE(action_id,merge_commit)
);
CREATE UNIQUE INDEX ao_merge_identity ON ao_merge_events(repository,number,merge_commit)
    WHERE merge_commit<>'';
CREATE INDEX ao_merge_stream ON ao_merge_events(repository,sequence);

-- +goose StatementBegin
CREATE TRIGGER ao_merge_receipt AFTER UPDATE OF response,merge_commit ON ao_merge_actions
WHEN NEW.response='unknown' OR (NEW.response='merged' AND NEW.merge_commit<>'') BEGIN
    INSERT INTO ao_merge_events(action_id,repository,number,merge_commit,occurred_at)
    VALUES(NEW.id,NEW.repository,NEW.number,NEW.merge_commit,
        COALESCE(NEW.merged_at_provider,NEW.receipt_at,NEW.started_at))
    ON CONFLICT DO NOTHING;
END;
-- +goose StatementEnd

-- Use the same save-time fence as the task completion journal. Its stream
-- change trigger resets all other sources to zero, so replace it atomically.
DROP TRIGGER task_completion_change;
-- +goose StatementBegin
CREATE TRIGGER task_completion_change AFTER UPDATE OF stream ON automation_subscriptions
WHEN NEW.stream<>OLD.stream AND NEW.stream NOT GLOB 'ao.pr.merged@*' BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(sequence) FROM task_completion_events
        WHERE NEW.stream GLOB 'ao.task.completed@*' AND scope=substr(NEW.stream,length('ao.task.completed@')+1)
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER ao_merge_subscribe AFTER INSERT ON automation_subscriptions
WHEN NEW.stream GLOB 'ao.pr.merged@*' BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(confirmation) FROM ao_merge_actions
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER ao_merge_change AFTER UPDATE OF stream ON automation_subscriptions
WHEN NEW.stream<>OLD.stream AND NEW.stream GLOB 'ao.pr.merged@*' BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(confirmation) FROM ao_merge_actions
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER ao_merge_baseline AFTER UPDATE OF start_after ON automation_subscriptions
WHEN NEW.stream GLOB 'ao.pr.merged@*' BEGIN
    UPDATE automation_subscriptions SET baseline=FALSE WHERE automation_id=NEW.automation_id;
    -- A receipt can precede delivery by many pages. Only skip events already delivered.
    UPDATE automation_sources SET cursor=CAST(MAX(CAST(cursor AS INTEGER),COALESCE((
        SELECT MAX(sequence) FROM ao_merge_events WHERE repository=substr(NEW.stream,length('ao.pr.merged@')+1)
    ),0)) AS TEXT)
    WHERE stream=NEW.stream AND NOT EXISTS (
        SELECT 1 FROM automation_subscriptions WHERE stream=NEW.stream AND automation_id<>NEW.automation_id
    );
END;
-- +goose StatementEnd

-- +goose Down
CREATE TABLE ao_merge_guard (n INTEGER CHECK(n=0));
INSERT INTO ao_merge_guard SELECT count(*) FROM automation_versions WHERE json_extract(NULLIF(event_trigger,''),'$.source')='ao.pr.merged';
DROP TABLE ao_merge_guard;
DROP TRIGGER ao_merge_baseline;
DROP TRIGGER ao_merge_change;
DROP TRIGGER ao_merge_subscribe;
DROP TRIGGER task_completion_change;
-- +goose StatementBegin
CREATE TRIGGER task_completion_change AFTER UPDATE OF stream ON automation_subscriptions
WHEN NEW.stream<>OLD.stream BEGIN
    UPDATE automation_subscriptions SET start_after=COALESCE((
        SELECT MAX(sequence) FROM task_completion_events
        WHERE NEW.stream GLOB 'ao.task.completed@*' AND scope=substr(NEW.stream,length('ao.task.completed@')+1)
    ),0) WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd
DROP TRIGGER ao_merge_receipt;
DROP TABLE ao_merge_events;
DROP TABLE ao_merge_actions;
