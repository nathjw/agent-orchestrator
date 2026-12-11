-- +goose Up
ALTER TABLE app_settings ADD COLUMN memory_directory TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN use_memories BOOLEAN NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE sessions DROP COLUMN use_memories;
ALTER TABLE app_settings DROP COLUMN memory_directory;
