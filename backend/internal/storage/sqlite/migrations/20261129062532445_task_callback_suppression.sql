-- +goose Up
-- Explicit task shutdown cancels callback delivery without cancelling work
-- already admitted to another task. Keep that decision separate from a
-- temporarily unavailable checkpoint callback that may later become pending.
ALTER TABLE coordination_work_requests ADD COLUMN wake_suppressed BOOLEAN NOT NULL DEFAULT 0 CHECK (wake_suppressed IN (0,1));

-- Preserve explicit suppression already recorded by the preceding workflow.
UPDATE coordination_work_requests SET wake_suppressed=1
WHERE wake_state='unavailable' AND wake_error='Task archived';

-- +goose Down
ALTER TABLE coordination_work_requests DROP COLUMN wake_suppressed;
