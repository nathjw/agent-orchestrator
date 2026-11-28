-- +goose Up
DROP TRIGGER telemetry_lifetime_sessions_insert;
DROP TRIGGER telemetry_lifetime_sessions_promote;
DROP TABLE telemetry_lifetime_sessions;
DROP TABLE telemetry_event;

-- +goose Down
-- Retired telemetry data is intentionally not restored.
