-- +goose Up
CREATE TABLE work_queue_continuations (
 original_request_id TEXT PRIMARY KEY REFERENCES coordination_work_requests(id) ON DELETE CASCADE,
 replacement_request_id TEXT NOT NULL UNIQUE REFERENCES coordination_work_requests(id) ON DELETE CASCADE,
 item_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL,
 created_at DATETIME NOT NULL,
 CHECK(original_request_id <> replacement_request_id)
);
CREATE INDEX work_queue_continuations_item ON work_queue_continuations(item_id);

CREATE TABLE work_queue_pauses (
 item_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL,
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 PRIMARY KEY(item_id,generation)
);

-- +goose Down
DROP TABLE work_queue_pauses;
DROP TABLE work_queue_continuations;
