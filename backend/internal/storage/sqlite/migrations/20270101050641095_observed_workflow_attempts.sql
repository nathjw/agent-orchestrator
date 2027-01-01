-- +goose Up
-- Hold checks for completions beyond the frozen cutoff until a later
-- sweep covers them. Empty means already released.
ALTER TABLE automation_events ADD COLUMN release_at TEXT NOT NULL DEFAULT '';
CREATE INDEX automation_deferred ON automation_events(stream,release_at) WHERE release_at<>'';
-- Exact equality for a scrubbed branch, kept out of public event payloads.
ALTER TABLE automation_events ADD COLUMN branch_digest TEXT NOT NULL DEFAULT '';

-- +goose Down
-- Do not release deferred attempts early or lose exact branch matching
-- for undecided checks. Completed decisions need neither field.
CREATE TABLE automation_workflow_guard (n INTEGER CHECK(n=0));
INSERT INTO automation_workflow_guard SELECT count(*) FROM automation_events WHERE release_at<>'';
INSERT INTO automation_workflow_guard
SELECT count(*) FROM automation_checks c JOIN automation_events e ON e.seq=c.event_seq
WHERE c.reason='' AND e.branch_digest<>'';
DROP TABLE automation_workflow_guard;
DROP INDEX automation_deferred;
ALTER TABLE automation_events DROP COLUMN release_at;
ALTER TABLE automation_events DROP COLUMN branch_digest;
