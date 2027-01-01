-- +goose Up
-- NULL inherits the immutable version. A manual opt-out must survive restart.
ALTER TABLE automation_runs ADD COLUMN mark_pending_override BOOLEAN;

-- +goose Down
-- Dropping an opt-out could grant permission when a run is released.
CREATE TABLE pending_grant_guard(n INTEGER CHECK(n=0));
INSERT INTO pending_grant_guard SELECT count(*) FROM automation_runs WHERE mark_pending_override IS NOT NULL;
DROP TABLE pending_grant_guard;
ALTER TABLE automation_runs DROP COLUMN mark_pending_override;
