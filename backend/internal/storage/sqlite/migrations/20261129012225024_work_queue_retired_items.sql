-- +goose Up
CREATE TABLE work_queue_retired_items (
    id TEXT PRIMARY KEY NOT NULL,
    deleted_at DATETIME NOT NULL
);

-- Preserve retirement already established by retained agent audit history.
INSERT INTO work_queue_retired_items(id,deleted_at)
SELECT item_id,MAX(created_at) FROM work_queue_draft_mutations m
WHERE NOT EXISTS(SELECT 1 FROM work_queue_items i WHERE i.id=m.item_id)
GROUP BY item_id;

-- A draft may be promoted before deletion. Retire all item identities so a
-- request from any earlier revision cannot target a newly created lifetime.
-- +goose StatementBegin
CREATE TRIGGER work_queue_item_retire AFTER DELETE ON work_queue_items BEGIN
 INSERT INTO work_queue_retired_items(id,deleted_at)
 VALUES(OLD.id,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(id) DO NOTHING;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_item_retire;
DROP TABLE work_queue_retired_items;
