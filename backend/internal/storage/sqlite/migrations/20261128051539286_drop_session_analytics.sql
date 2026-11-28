-- +goose Up
DROP TABLE session_telemetry;

-- +goose Down
-- Retired session analytics are intentionally not restored.
