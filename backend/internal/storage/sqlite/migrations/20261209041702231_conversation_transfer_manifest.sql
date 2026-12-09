-- +goose Up
ALTER TABLE conversation_branches ADD COLUMN transfer_manifest TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE conversation_branches DROP COLUMN transfer_manifest;
