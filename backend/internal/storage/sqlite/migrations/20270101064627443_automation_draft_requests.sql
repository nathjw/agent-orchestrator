-- +goose Up
-- The first request ID stays in the immutable receipt. Extra IDs that
-- replay its content must remain bound even after the draft is deleted.
CREATE TABLE automation_draft_aliases (
    original_run_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    item_id TEXT NOT NULL REFERENCES automation_draft_receipts(item_id),
    PRIMARY KEY(original_run_id, request_id)
);
-- +goose StatementBegin
CREATE TRIGGER immutable_automation_draft_alias_update BEFORE UPDATE ON automation_draft_aliases
BEGIN
    SELECT RAISE(ABORT,'immutable automation draft alias');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER immutable_automation_draft_alias_delete BEFORE DELETE ON automation_draft_aliases
BEGIN
    SELECT RAISE(ABORT,'immutable automation draft alias');
END;
-- +goose StatementEnd

-- +goose Down
CREATE TABLE draft_alias_guard(n INTEGER CHECK(n=0));
INSERT INTO draft_alias_guard SELECT count(*) FROM automation_draft_aliases;
DROP TABLE draft_alias_guard;
DROP TABLE automation_draft_aliases;
