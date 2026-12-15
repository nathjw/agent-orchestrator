-- +goose Up
-- Only the rollback of a seed can undo its automatic source assignment.
-- Keep the issued revision so a later write cannot reuse an observed value.
ALTER TABLE task_group_memberships ADD COLUMN joined_by_seed TEXT REFERENCES sessions(id) ON DELETE SET NULL;
ALTER TABLE task_group_memberships ADD COLUMN prior_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_group_memberships ADD COLUMN rolled_back_revision INTEGER NOT NULL DEFAULT 0;
CREATE INDEX task_group_seed_joins ON task_group_memberships(joined_by_seed) WHERE joined_by_seed IS NOT NULL;

-- +goose Down
DROP INDEX task_group_seed_joins;
ALTER TABLE task_group_memberships DROP COLUMN rolled_back_revision;
ALTER TABLE task_group_memberships DROP COLUMN prior_revision;
ALTER TABLE task_group_memberships DROP COLUMN joined_by_seed;
