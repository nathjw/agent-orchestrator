-- +goose Up
-- Keep both receipt orderings aligned with projectMessages. Changing the
-- revision of ordinary transcript text invalidates saved annotation ranges.
CREATE VIEW conversation_delivery_inputs AS
SELECT id, turn_id FROM conversation_messages
WHERE role = 'user' AND authored_by_user = 0
    AND CASE WHEN json_valid(message_metadata_json) THEN
        json_extract(message_metadata_json, '$.version') = 1
        AND json_extract(message_metadata_json, '$.sourceKind') IN (
            'agent_message', 'agent_progress', 'worker_report', 'work_result',
            'queue_notice', 'pause_notice', 'joined_request'
        )
    ELSE 0 END;

DROP TRIGGER conversation_receipted_batch_link;
DROP TRIGGER conversation_input_receipt_insert;

-- +goose StatementBegin
CREATE TRIGGER conversation_input_receipt_insert AFTER INSERT ON conversation_input_receipts
BEGIN
    UPDATE conversation_messages SET revision = revision + 1, updated_at = NEW.accepted_at
    WHERE id IN (
        SELECT id FROM conversation_delivery_inputs WHERE turn_id IN (
            SELECT NEW.turn_id
            UNION ALL
            SELECT id FROM conversation_turns WHERE promoted_to_turn_id = NEW.turn_id
                AND batched_input = 1 AND batch_delivery_kind = 'drain'
        )
    );
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER conversation_receipted_batch_link AFTER UPDATE OF promoted_to_turn_id, batched_input, batch_delivery_kind ON conversation_turns
WHEN NEW.batched_input = 1 AND NEW.batch_delivery_kind = 'drain'
    AND (OLD.promoted_to_turn_id IS NOT NEW.promoted_to_turn_id
        OR OLD.batched_input != 1 OR OLD.batch_delivery_kind != 'drain')
    AND EXISTS (SELECT 1 FROM conversation_input_receipts WHERE turn_id = NEW.promoted_to_turn_id)
BEGIN
    UPDATE conversation_messages SET revision = revision + 1,
        updated_at = (SELECT accepted_at FROM conversation_input_receipts WHERE turn_id = NEW.promoted_to_turn_id)
    WHERE id IN (SELECT id FROM conversation_delivery_inputs WHERE turn_id = NEW.id);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER conversation_receipted_batch_link;
DROP TRIGGER conversation_input_receipt_insert;
DROP VIEW conversation_delivery_inputs;

-- +goose StatementBegin
CREATE TRIGGER conversation_receipted_batch_link AFTER UPDATE OF promoted_to_turn_id, batched_input, batch_delivery_kind ON conversation_turns
WHEN NEW.batched_input = 1 AND NEW.batch_delivery_kind = 'drain'
    AND (OLD.promoted_to_turn_id IS NOT NEW.promoted_to_turn_id
        OR OLD.batched_input != 1 OR OLD.batch_delivery_kind != 'drain')
    AND EXISTS (SELECT 1 FROM conversation_input_receipts WHERE turn_id = NEW.promoted_to_turn_id)
BEGIN
    UPDATE conversation_messages SET revision = revision + 1,
        updated_at = (SELECT accepted_at FROM conversation_input_receipts WHERE turn_id = NEW.promoted_to_turn_id)
    WHERE turn_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER conversation_input_receipt_insert AFTER INSERT ON conversation_input_receipts
BEGIN
    UPDATE conversation_messages SET revision = revision + 1, updated_at = NEW.accepted_at
    WHERE turn_id = NEW.turn_id OR turn_id IN (
        SELECT id FROM conversation_turns WHERE promoted_to_turn_id = NEW.turn_id
            AND batched_input = 1 AND batch_delivery_kind = 'drain'
    );
END;
-- +goose StatementEnd
