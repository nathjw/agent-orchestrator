-- +goose Up
-- The board and queue read completed and failed passes as well as running ones.
CREATE INDEX review_run_current_head
ON review_run(session_id, pr_url, target_sha, harness, created_at DESC, id DESC)
WHERE parent_run_id = '';

-- +goose Down
DROP INDEX review_run_current_head;
