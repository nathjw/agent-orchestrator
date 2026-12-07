-- +goose Up
ALTER TABLE sessions ADD COLUMN task_type TEXT NOT NULL DEFAULT 'implementation'
    CHECK (task_type IN ('implementation', 'planning', 'pr_review'));

UPDATE work_queue_items SET settings_json = json_set(settings_json, '$.taskType', 'implementation')
WHERE json_extract(settings_json, '$.taskType') IS NULL;

-- +goose Down
ALTER TABLE sessions DROP COLUMN task_type;
