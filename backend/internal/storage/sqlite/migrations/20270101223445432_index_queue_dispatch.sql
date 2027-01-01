-- +goose Up
CREATE INDEX queue_by_dispatch ON work_queue_items(dispatch_id) WHERE dispatch_id <> '';

-- +goose Down
DROP INDEX queue_by_dispatch;
