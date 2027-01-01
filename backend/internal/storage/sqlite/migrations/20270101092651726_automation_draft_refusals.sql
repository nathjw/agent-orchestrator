-- +goose Up
-- One first refusal per immutable creation receipt. A later queue edit
-- or deletion cannot turn a refusal into a successful approval.
CREATE TABLE automation_draft_refusals (
    item_id TEXT PRIMARY KEY NOT NULL REFERENCES automation_draft_receipts(item_id),
    created_at DATETIME NOT NULL
);

-- +goose Down
CREATE TABLE refusal_guard(n INTEGER CHECK(n=0));
INSERT INTO refusal_guard SELECT count(*) FROM automation_draft_refusals;
DROP TABLE refusal_guard;
DROP TABLE automation_draft_refusals;
