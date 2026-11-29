-- +goose Up
-- A reopened work epoch must receive new delivery evidence. Initial tasks may
-- use any attached merged PR; a restored/reopened task needs a later merge.
ALTER TABLE task_workflows ADD COLUMN delivery_after TIMESTAMP;
UPDATE task_workflows SET delivery_after=updated_at WHERE lifecycle='open' AND epoch>1;

-- +goose Down
ALTER TABLE task_workflows DROP COLUMN delivery_after;
