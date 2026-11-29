-- +goose Up
-- Admission is recorded before drained followers are linked. Invalidate those
-- messages when the link arrives, without delaying or rewriting the receipt.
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

-- Use the existing partial carrier index for receipt-after-link ordering too.
DROP TRIGGER conversation_input_receipt_insert;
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

-- +goose Down
DROP TRIGGER conversation_receipted_batch_link;
DROP TRIGGER conversation_input_receipt_insert;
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
