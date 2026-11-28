-- +goose Up
DROP TABLE usage_project_identity;
DROP TABLE usage_message_summary;
DROP TABLE usage_pr_measurement;

-- +goose Down
-- Retired export identities and measurements are intentionally not restored.
