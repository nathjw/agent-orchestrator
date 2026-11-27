-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN draft BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (draft IN (FALSE, TRUE) AND (draft = FALSE OR state = 'pending'));

-- +goose Down
ALTER TABLE work_queue_items DROP COLUMN draft;
