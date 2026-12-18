-- name: InsertConversationUsageSample :exec
INSERT INTO conversation_usage_samples (
    id, conversation_id, owner_kind, owner_id, branch_id, turn_id,
    controller_generation, harness, model_id, sampled_at, source_epoch,
    epoch_known, context_reported, cost_reported, context_used, context_window,
    input_tokens, output_tokens, cached_tokens, total_tokens, cost, currency,
    context_details_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO NOTHING;

-- name: ListConversationUsageSamples :many
SELECT * FROM conversation_usage_samples
WHERE conversation_id = ? AND owner_kind = ? AND owner_id = ?
ORDER BY sampled_at DESC, id DESC LIMIT ?;

-- name: LatestConversationContextDetails :one
SELECT * FROM conversation_usage_samples
WHERE conversation_id = ? AND owner_kind = ? AND owner_id = ?
    AND context_details_json IS NOT NULL
ORDER BY sampled_at DESC, id DESC LIMIT 1;

-- name: ListInspectionOwnerCosts :many
WITH counters AS (
 SELECT samples.owner_kind, samples.owner_id,
        COALESCE(NULLIF(branch.provider_conversation_id, ''), samples.branch_id) AS native_id,
        CASE WHEN samples.epoch_known = 1 THEN samples.source_epoch ELSE 'unknown' END AS epoch,
        MAX(samples.cost) AS amount, MIN(samples.epoch_known) AS epoch_known
 FROM conversation_usage_samples samples
 LEFT JOIN conversation_branches branch ON branch.id = samples.branch_id
 WHERE samples.cost_reported = 1 AND samples.currency = 'USD'
   AND samples.cost IS NOT NULL AND samples.harness = 'claude-code'
 GROUP BY samples.owner_kind, samples.owner_id, native_id, epoch
)
SELECT owner_kind, owner_id, CAST(native_id AS TEXT) AS native_id,
       CAST(COALESCE(MAX(CASE WHEN epoch_known = 1 THEN amount END), MAX(amount), 0.0) AS REAL) AS amount,
       CAST(MAX(epoch_known) AS INTEGER) AS epochs_known
FROM counters
GROUP BY owner_kind, owner_id, native_id;

-- name: ListChatCostReadings :many
-- Include turns without a reading in the predecessor check. A gap in coverage
-- cannot be charged to the next prompt. Never load context JSON for the gutter.
WITH ordered_turns AS (
    SELECT t.id, t.branch_id, t.started_at, t.completed_at,
           CAST(COALESCE(LAG(t.id) OVER (
               PARTITION BY t.branch_id ORDER BY t.started_at, t.id
           ), '') AS TEXT) AS previous_id
    FROM conversation_turns t
    WHERE t.conversation_id = sqlc.arg(conversation_id) AND t.started_at IS NOT NULL
)
SELECT s.branch_id, s.turn_id, s.sampled_at, s.cost, t.started_at,
       CAST(COALESCE(t.previous_id, '') AS TEXT) AS previous_id,
       CAST(CASE WHEN b.id IS NOT NULL AND b.parent_branch_id IS NULL
                      AND b.strategy IN ('', 'native') THEN 1 ELSE 0 END AS INTEGER) AS root_branch
FROM conversation_usage_samples s
LEFT JOIN ordered_turns t ON t.id = s.turn_id AND t.branch_id = s.branch_id
    AND (t.completed_at IS NULL OR s.sampled_at <= t.completed_at)
LEFT JOIN conversation_branches b ON b.id = s.branch_id AND b.conversation_id = s.conversation_id
WHERE s.conversation_id = sqlc.arg(conversation_id) AND s.owner_kind = sqlc.arg(owner_kind)
    AND s.owner_id = sqlc.arg(owner_id) AND s.harness = 'claude-code'
    AND s.cost_reported = 1 AND s.currency = 'USD' AND s.cost IS NOT NULL
ORDER BY s.sampled_at DESC, s.rowid DESC LIMIT 2001;
