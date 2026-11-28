-- +goose Up
ALTER TABLE app_settings DROP COLUMN computer_use;

-- +goose Down
-- Removed desktop computer-use data is intentionally not restored.
