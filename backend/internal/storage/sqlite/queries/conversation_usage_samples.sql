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
