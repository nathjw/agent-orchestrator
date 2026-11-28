-- +goose Up
DROP TABLE agent_switches;

-- +goose Down
-- Retired switch history is intentionally not restored.
