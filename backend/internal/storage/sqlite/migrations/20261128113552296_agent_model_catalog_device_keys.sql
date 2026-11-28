-- +goose Up

DROP TRIGGER agent_model_catalog_cdc_insert;
DROP TRIGGER agent_model_catalog_cdc_update;

CREATE TABLE agent_model_catalog_device (
    agent_id TEXT NOT NULL,
    binary_version TEXT NOT NULL DEFAULT '',
    catalog_json TEXT NOT NULL,
    source TEXT NOT NULL,
    fetched_at TIMESTAMP NOT NULL, metadata_json TEXT NOT NULL DEFAULT '{}'
    CHECK (json_valid(metadata_json)), input_fingerprint TEXT NOT NULL DEFAULT '', last_success_at TIMESTAMP, refresh_state TEXT NOT NULL DEFAULT 'idle'
    CHECK (refresh_state IN ('idle', 'queued', 'refreshing', 'error')), refresh_error TEXT NOT NULL DEFAULT '', retry_count INTEGER NOT NULL DEFAULT 0, retry_at TIMESTAMP, generation INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (agent_id)
);

INSERT INTO agent_model_catalog_device (agent_id, binary_version, catalog_json, source, fetched_at, metadata_json, input_fingerprint, last_success_at, refresh_state, refresh_error, retry_count, retry_at, generation)
SELECT agent_id, binary_version, json_remove(catalog_json, '$.metadata.scope'), source, fetched_at, json_remove(metadata_json, '$.scope'), input_fingerprint, last_success_at, refresh_state, refresh_error, retry_count, retry_at, generation FROM agent_model_catalog WHERE project_id = '' AND json_valid(catalog_json);
DROP TABLE agent_model_catalog;
ALTER TABLE agent_model_catalog_device RENAME TO agent_model_catalog;

-- +goose StatementBegin
CREATE TRIGGER agent_model_catalog_cdc_insert
AFTER INSERT ON agent_model_catalog
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT projects.id, NULL, 'session_updated',
        json_object('kind', 'model_catalog', 'agentId', NEW.agent_id, 'projectId', projects.id),
        datetime('now')
    FROM projects
    WHERE projects.archived_at IS NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER agent_model_catalog_cdc_update
AFTER UPDATE ON agent_model_catalog
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT projects.id, NULL, 'session_updated',
        json_object('kind', 'model_catalog', 'agentId', NEW.agent_id, 'projectId', projects.id),
        datetime('now')
    FROM projects
    WHERE projects.archived_at IS NULL;
END;
-- +goose StatementEnd

-- +goose Down
-- Scoped catalog data is deliberately purged and cannot be restored.
