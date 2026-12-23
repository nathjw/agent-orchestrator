-- +goose Up
-- After dispatch starts, an absent reservation alone cannot distinguish
-- an admitted brief from one withdrawn by receipt inspection.
ALTER TABLE workflow_chat_openings ADD COLUMN withdrawn BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
-- Older readers treat every row as an active reservation.
DELETE FROM workflow_chat_openings WHERE withdrawn=1;
ALTER TABLE workflow_chat_openings DROP COLUMN withdrawn;
