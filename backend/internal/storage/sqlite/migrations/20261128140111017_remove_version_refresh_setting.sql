-- +goose Up
ALTER TABLE app_settings DROP COLUMN version_refresh;

-- +goose Down
-- Removed automatic-refresh preferences are intentionally not reconstructed.
