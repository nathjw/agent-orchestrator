-- +goose Up
ALTER TABLE planning_results ADD COLUMN presentation_only BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE planning_results ADD COLUMN turn_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE planning_results DROP COLUMN turn_id;
ALTER TABLE planning_results DROP COLUMN presentation_only;
