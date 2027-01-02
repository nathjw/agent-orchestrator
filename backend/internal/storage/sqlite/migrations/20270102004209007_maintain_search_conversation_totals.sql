-- +goose Up
-- Keep the additive parts of the search stamp in the same transaction as
-- the transcript. Existing indexes supply maxima even after rows are deleted.
CREATE TABLE search_conversation_totals (
    conversation_id TEXT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
    message_count INTEGER NOT NULL DEFAULT 0,
    message_revisions INTEGER NOT NULL DEFAULT 0,
    activity_count INTEGER NOT NULL DEFAULT 0,
    activity_revisions INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

INSERT INTO search_conversation_totals (
    conversation_id, message_count, message_revisions, activity_count, activity_revisions
)
SELECT c.id, COALESCE(m.n, 0), COALESCE(m.revisions, 0), COALESCE(a.n, 0), COALESCE(a.revisions, 0)
FROM conversations c
LEFT JOIN (
    SELECT conversation_id, COUNT(*) AS n, SUM(revision) AS revisions
    FROM conversation_messages GROUP BY conversation_id
) m ON m.conversation_id = c.id
LEFT JOIN (
    SELECT conversation_id, COUNT(*) AS n, SUM(revision) AS revisions
    FROM conversation_activities GROUP BY conversation_id
) a ON a.conversation_id = c.id;

CREATE INDEX search_changed_turns ON conversation_turns(conversation_id, rolled_back_at, completed_at)
    WHERE rolled_back_at IS NOT NULL OR state = 'cancelled';

-- +goose StatementBegin
CREATE TRIGGER search_totals_conversation_insert AFTER INSERT ON conversations
BEGIN
    INSERT INTO search_conversation_totals(conversation_id) VALUES (NEW.id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_message_insert AFTER INSERT ON conversation_messages
BEGIN
    UPDATE search_conversation_totals
    SET message_count = message_count + 1, message_revisions = message_revisions + NEW.revision
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_message_delete AFTER DELETE ON conversation_messages
BEGIN
    UPDATE search_conversation_totals
    SET message_count = message_count - 1, message_revisions = message_revisions - OLD.revision
    WHERE conversation_id = OLD.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_message_revision AFTER UPDATE OF revision ON conversation_messages
WHEN NEW.conversation_id = OLD.conversation_id AND NEW.revision <> OLD.revision
BEGIN
    UPDATE search_conversation_totals
    SET message_revisions = message_revisions + (NEW.revision - OLD.revision)
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_message_move AFTER UPDATE OF conversation_id ON conversation_messages
WHEN NEW.conversation_id <> OLD.conversation_id
BEGIN
    UPDATE search_conversation_totals
    SET message_count = message_count - 1, message_revisions = message_revisions - OLD.revision
    WHERE conversation_id = OLD.conversation_id;
    UPDATE search_conversation_totals
    SET message_count = message_count + 1, message_revisions = message_revisions + NEW.revision
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_activity_insert AFTER INSERT ON conversation_activities
BEGIN
    UPDATE search_conversation_totals
    SET activity_count = activity_count + 1, activity_revisions = activity_revisions + NEW.revision
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_activity_delete AFTER DELETE ON conversation_activities
BEGIN
    UPDATE search_conversation_totals
    SET activity_count = activity_count - 1, activity_revisions = activity_revisions - OLD.revision
    WHERE conversation_id = OLD.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_activity_revision AFTER UPDATE OF revision ON conversation_activities
WHEN NEW.conversation_id = OLD.conversation_id AND NEW.revision <> OLD.revision
BEGIN
    UPDATE search_conversation_totals
    SET activity_revisions = activity_revisions + (NEW.revision - OLD.revision)
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_totals_activity_move AFTER UPDATE OF conversation_id ON conversation_activities
WHEN NEW.conversation_id <> OLD.conversation_id
BEGIN
    UPDATE search_conversation_totals
    SET activity_count = activity_count - 1, activity_revisions = activity_revisions - OLD.revision
    WHERE conversation_id = OLD.conversation_id;
    UPDATE search_conversation_totals
    SET activity_count = activity_count + 1, activity_revisions = activity_revisions + NEW.revision
    WHERE conversation_id = NEW.conversation_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER search_totals_activity_move;
DROP TRIGGER search_totals_activity_revision;
DROP TRIGGER search_totals_activity_delete;
DROP TRIGGER search_totals_activity_insert;
DROP TRIGGER search_totals_message_move;
DROP TRIGGER search_totals_message_revision;
DROP TRIGGER search_totals_message_delete;
DROP TRIGGER search_totals_message_insert;
DROP TRIGGER search_totals_conversation_insert;
DROP INDEX search_changed_turns;
DROP TABLE search_conversation_totals;
