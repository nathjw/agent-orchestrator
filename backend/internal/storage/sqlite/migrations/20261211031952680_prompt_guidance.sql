-- +goose Up
ALTER TABLE app_settings ADD COLUMN prompt_guidance TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(prompt_guidance) AND json_type(prompt_guidance) = 'object');

-- +goose Down
ALTER TABLE app_settings DROP COLUMN prompt_guidance;
