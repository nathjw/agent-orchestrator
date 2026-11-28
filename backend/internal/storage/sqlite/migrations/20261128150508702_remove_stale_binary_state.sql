-- +goose Up
DROP TRIGGER sessions_stale_binary_cdc_update;
ALTER TABLE sessions DROP COLUMN stale_binary_since;
ALTER TABLE sessions DROP COLUMN stale_binary_version;
ALTER TABLE sessions DROP COLUMN stale_binary_launch;

-- +goose Down
-- Retired live-update state is intentionally not reconstructed.
