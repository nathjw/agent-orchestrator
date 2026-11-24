-- +goose Up
ALTER TABLE coordination_work_requests ADD COLUMN dispatch_message TEXT NOT NULL DEFAULT '';
-- Bind members before launch, closing the fast-completion subscription race.
CREATE TABLE coordination_join_members (
    request_id TEXT PRIMARY KEY,
    join_request_id TEXT NOT NULL REFERENCES coordination_work_requests(id),
    lead_session_id TEXT NOT NULL,
    CHECK (request_id <> join_request_id)
);
CREATE INDEX coordination_join_request ON coordination_join_members(join_request_id);

-- +goose Down
DROP TABLE coordination_join_members;
ALTER TABLE coordination_work_requests DROP COLUMN dispatch_message;
