-- +goose Up

ALTER TABLE coordination_work_requests ADD COLUMN dispatch_started_at DATETIME;

-- +goose Down

ALTER TABLE coordination_work_requests DROP COLUMN dispatch_started_at;
