-- +goose Up
-- No historical backfill: provider bindings may precede actual input admission.
CREATE TABLE conversation_input_receipts (
    turn_id TEXT PRIMARY KEY REFERENCES conversation_turns(id) ON DELETE CASCADE,
    provider_turn_id TEXT NOT NULL,
    accepted_at DATETIME NOT NULL
);

CREATE INDEX conversation_steer_activity_receipt ON conversation_steer_deliveries(conversation_id, activity_id);

-- Receipt changes must invalidate message rows carried on existing snapshots.
-- +goose StatementBegin
CREATE TRIGGER conversation_input_receipt_insert AFTER INSERT ON conversation_input_receipts
BEGIN
    UPDATE conversation_messages SET revision = revision + 1, updated_at = NEW.accepted_at
    WHERE turn_id = NEW.turn_id OR turn_id IN (
        SELECT id FROM conversation_turns WHERE promoted_to_turn_id = NEW.turn_id
            AND batch_delivery_kind = 'drain'
    );
END;
-- +goose StatementEnd

-- +goose Down
DROP INDEX conversation_steer_activity_receipt;
DROP TRIGGER conversation_input_receipt_insert;
DROP TABLE conversation_input_receipts;
