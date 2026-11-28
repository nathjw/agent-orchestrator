-- +goose Up
ALTER TABLE app_settings DROP COLUMN cloud_offering;

-- +goose Down
-- The hard fork does not restore retired Cloud configuration.
