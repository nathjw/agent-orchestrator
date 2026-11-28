-- +goose Up
DELETE FROM agent_model_catalog WHERE project_id <> '';

-- +goose Down
-- Retired cached catalogs are disposable and are not restored.
