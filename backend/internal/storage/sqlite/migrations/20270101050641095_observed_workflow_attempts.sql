-- +goose Up
-- A completion observed beyond the frozen cutoff is durable but has no
-- checks until a later sweep covers it. Empty means already released.
ALTER TABLE automation_events ADD COLUMN release_at TEXT NOT NULL DEFAULT '';
CREATE INDEX automation_deferred ON automation_events(stream,release_at) WHERE release_at<>'';
-- Exact equality for a scrubbed branch, kept out of public event payloads.
ALTER TABLE automation_events ADD COLUMN branch_digest TEXT NOT NULL DEFAULT '';

-- +goose Down
DROP INDEX automation_deferred;
ALTER TABLE automation_events DROP COLUMN release_at;
ALTER TABLE automation_events DROP COLUMN branch_digest;
