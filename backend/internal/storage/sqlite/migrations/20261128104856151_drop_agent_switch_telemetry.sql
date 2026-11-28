-- +goose Up
DROP TABLE agent_switch_failure_delivery_state;
DROP TABLE agent_switch_failure_outbox;
DROP TABLE agent_switch_failure_receipts;
DROP TABLE agent_switch_failure_policy;

-- +goose Down
-- Retired telemetry data and storage are intentionally not restored.
