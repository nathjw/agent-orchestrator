-- +goose Up
ALTER TABLE app_settings ADD COLUMN general_agents TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(general_agents) AND json_type(general_agents) = 'array');

-- +goose Down
ALTER TABLE app_settings DROP COLUMN general_agents;
