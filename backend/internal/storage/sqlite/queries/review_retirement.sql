-- name: AdmitReviewChatRetirement :execrows
INSERT INTO review_chat_retirements (review_id, controller_generation, host_identity, retry_at)
SELECT review.id, review.controller_generation, sqlc.arg(host_identity), sqlc.arg(retry_at)
FROM review WHERE review.id = sqlc.arg(review_id) AND review.controller_generation = sqlc.arg(generation)
    AND review.interface_mode = 'chat' AND review.is_archived = FALSE
    AND NOT EXISTS (SELECT 1 FROM review_run WHERE review_run.review_id = review.id AND review_run.status = 'running')
    AND NOT EXISTS (SELECT 1 FROM conversation_turns WHERE conversation_turns.handled_by_review_id = review.id
        AND conversation_turns.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled'))
ON CONFLICT (review_id) DO NOTHING;

-- name: GetReviewChatRetirement :one
SELECT retirement.* FROM review_chat_retirements retirement
JOIN review ON review.id = retirement.review_id AND review.controller_generation = retirement.controller_generation
WHERE retirement.review_id = ? AND review.interface_mode = 'chat' AND review.is_archived = FALSE;

-- name: ClaimReviewChatRetirement :execrows
UPDATE review_chat_retirements SET attempts = attempts + 1, retry_at = sqlc.arg(next_retry_at)
WHERE review_chat_retirements.review_id = sqlc.arg(review_id) AND review_chat_retirements.controller_generation = sqlc.arg(generation)
    AND host_identity = sqlc.arg(host_identity) AND attempts = sqlc.arg(attempts)
    AND state = 'pending' AND retry_at <= sqlc.arg(now)
    AND EXISTS (SELECT 1 FROM review WHERE review.id = review_chat_retirements.review_id AND review.controller_generation = sqlc.arg(generation)
        AND review.interface_mode = 'chat' AND review.is_archived = FALSE);

-- name: FinishReviewChatRetirement :execrows
UPDATE review_chat_retirements SET state = sqlc.arg(state), last_error = sqlc.arg(last_error)
WHERE review_chat_retirements.review_id = sqlc.arg(review_id) AND review_chat_retirements.controller_generation = sqlc.arg(generation)
    AND host_identity = sqlc.arg(host_identity) AND attempts = sqlc.arg(attempts) AND state = 'pending'
    AND EXISTS (SELECT 1 FROM review WHERE review.id = review_chat_retirements.review_id AND review.controller_generation = sqlc.arg(generation)
        AND review.interface_mode = 'chat' AND review.is_archived = FALSE);

-- name: CancelReviewChatRetirement :exec
DELETE FROM review_chat_retirements WHERE review_id = ? AND controller_generation = ?;

-- name: ReviewChatRetirementHasWork :one
SELECT EXISTS (
    SELECT 1 FROM review_run WHERE review_run.review_id = sqlc.arg(review_id) AND review_run.status = 'running'
    UNION ALL
    SELECT 1 FROM conversation_turns WHERE conversation_turns.handled_by_review_id = sqlc.arg(review_id)
        AND conversation_turns.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
);
