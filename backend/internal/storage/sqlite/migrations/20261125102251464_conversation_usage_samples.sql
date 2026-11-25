-- +goose Up

-- Measured provider facts for inspection; these never drive activity/status.
CREATE TABLE conversation_usage_samples (
    id TEXT PRIMARY KEY NOT NULL,
    conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    owner_kind TEXT NOT NULL CHECK (owner_kind IN ('session', 'review')),
    owner_id TEXT NOT NULL,
    branch_id TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    controller_generation TEXT NOT NULL,
    harness TEXT NOT NULL,
    model_id TEXT NOT NULL DEFAULT '',
    sampled_at DATETIME NOT NULL,
    source_epoch TEXT NOT NULL DEFAULT '',
    epoch_known INTEGER NOT NULL DEFAULT 0 CHECK (epoch_known IN (0, 1)),
    context_reported INTEGER NOT NULL CHECK (context_reported IN (0, 1)),
    cost_reported INTEGER NOT NULL CHECK (cost_reported IN (0, 1)),
    context_used INTEGER NOT NULL CHECK (context_used >= 0),
    context_window INTEGER NOT NULL CHECK (context_window >= 0),
    input_tokens INTEGER NOT NULL CHECK (input_tokens >= 0),
    output_tokens INTEGER NOT NULL CHECK (output_tokens >= 0),
    cached_tokens INTEGER NOT NULL CHECK (cached_tokens >= 0),
    total_tokens INTEGER NOT NULL CHECK (total_tokens >= 0),
    cost REAL CHECK (cost IS NULL OR cost >= 0),
    currency TEXT NOT NULL DEFAULT '',
    context_details_json TEXT CHECK (context_details_json IS NULL OR json_valid(context_details_json))
);
CREATE INDEX conversation_usage_samples_owner_time ON conversation_usage_samples(owner_kind, owner_id, sampled_at, id);
CREATE INDEX conversation_usage_samples_conversation_time ON conversation_usage_samples(conversation_id, sampled_at, id);

-- +goose Down

DROP TABLE conversation_usage_samples;
