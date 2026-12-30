-- +goose Up
-- A version belongs to the feed fact, never to a reader. Pre-upgrade facts
-- share version zero. Keep just the latest version per live source, even if
-- observations arrive out of timestamp order or a source ID is reused.
CREATE TABLE inbox_clock (
    epoch TEXT PRIMARY KEY,
    version INTEGER NOT NULL
);
INSERT INTO inbox_clock VALUES (lower(hex(randomblob(16))), 0);
CREATE TABLE inbox_versions (
    source TEXT NOT NULL,
    ref TEXT NOT NULL,
    project TEXT NOT NULL,
    version INTEGER NOT NULL,
    PRIMARY KEY(source,ref)
) WITHOUT ROWID;
CREATE INDEX inbox_project_version ON inbox_versions(project,version);

-- Allocate revisions in commit order, including when an older event first
-- enters this project. Keep unrelated projects out of its high-water mark.
CREATE VIEW inbox_event AS SELECT source,ref,project FROM inbox_versions;
-- +goose StatementBegin
CREATE TRIGGER inbox_event_version INSTEAD OF INSERT ON inbox_event BEGIN
    UPDATE inbox_clock SET version=version+1;
    INSERT INTO inbox_versions(source,ref,project,version)
    VALUES(NEW.source,NEW.ref,COALESCE(NEW.project,''),(SELECT version FROM inbox_clock))
    ON CONFLICT(source,ref) DO UPDATE SET project=excluded.project, version=excluded.version;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER inbox_session_insert AFTER INSERT ON sessions BEGIN
    INSERT INTO inbox_event VALUES ('session',NEW.id,NEW.project_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_session_update AFTER UPDATE ON sessions
WHEN OLD.updated_at IS NOT NEW.updated_at OR OLD.activity_state IS NOT NEW.activity_state
 OR OLD.created_at IS NOT NEW.created_at OR OLD.project_id IS NOT NEW.project_id BEGIN
    INSERT INTO inbox_event VALUES ('session',NEW.id,NEW.project_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_session_delete AFTER DELETE ON sessions BEGIN
    DELETE FROM inbox_versions WHERE source='session' AND ref=OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER inbox_notice_insert AFTER INSERT ON notifications BEGIN
    INSERT INTO inbox_event VALUES ('notice',NEW.id,NEW.project_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_notice_update AFTER UPDATE ON notifications
WHEN OLD.created_at IS NOT NEW.created_at OR OLD.type IS NOT NEW.type OR OLD.title IS NOT NEW.title
 OR OLD.project_id IS NOT NEW.project_id OR (OLD.status IS NOT NEW.status AND NEW.status='unread')
 OR (OLD.dismissed_at IS NOT NULL AND NEW.dismissed_at IS NULL) BEGIN
    INSERT INTO inbox_event VALUES ('notice',NEW.id,NEW.project_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_notice_delete AFTER DELETE ON notifications BEGIN
    DELETE FROM inbox_versions WHERE source='notice' AND ref=OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER inbox_ci_insert AFTER INSERT ON pr WHEN NEW.ci_state<>'unknown' BEGIN
    INSERT INTO inbox_event VALUES ('ci',NEW.url,(SELECT project_id FROM sessions WHERE id=NEW.session_id));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_ci_update AFTER UPDATE ON pr
WHEN OLD.ci_state IS NOT NEW.ci_state OR OLD.url IS NOT NEW.url OR OLD.session_id IS NOT NEW.session_id
 OR COALESCE(OLD.ci_observed_at,OLD.updated_at) IS NOT COALESCE(NEW.ci_observed_at,NEW.updated_at) BEGIN
    DELETE FROM inbox_versions WHERE source='ci' AND ref=OLD.url;
    INSERT INTO inbox_event SELECT 'ci',NEW.url,project_id FROM sessions WHERE id=NEW.session_id AND NEW.ci_state<>'unknown';
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_ci_delete AFTER DELETE ON pr BEGIN
    DELETE FROM inbox_versions WHERE source='ci' AND ref=OLD.url;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER inbox_message_insert AFTER INSERT ON conversation_messages
WHEN NEW.origin='automation' AND NEW.authored_by_user=0 BEGIN
    INSERT INTO inbox_event VALUES ('automation',NEW.id,(SELECT s.project_id FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_message_update AFTER UPDATE ON conversation_messages
WHEN NEW.origin='automation' AND NEW.authored_by_user=0 AND
 (OLD.created_at IS NOT NEW.created_at OR OLD.origin IS NOT NEW.origin OR OLD.authored_by_user IS NOT NEW.authored_by_user
 OR OLD.conversation_id IS NOT NEW.conversation_id OR OLD.branch_id IS NOT NEW.branch_id) BEGIN
    INSERT INTO inbox_event VALUES ('automation',NEW.id,(SELECT s.project_id FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER inbox_message_delete AFTER DELETE ON conversation_messages BEGIN
    DELETE FROM inbox_versions WHERE source='automation' AND ref=OLD.id;
END;
-- +goose StatementEnd

-- A different branch or owner can expose older instructions for the first time.
-- +goose StatementBegin
CREATE TRIGGER inbox_conversation_update AFTER UPDATE ON conversations
WHEN OLD.current_session_id IS NOT NEW.current_session_id OR OLD.active_branch_id IS NOT NEW.active_branch_id BEGIN
    INSERT INTO inbox_event SELECT 'automation',m.id,s.project_id
    FROM conversation_messages m JOIN sessions s ON s.id=NEW.current_session_id
    WHERE m.conversation_id=NEW.id AND m.origin='automation' AND m.authored_by_user=0
      AND (m.branch_id='' OR m.branch_id=NEW.active_branch_id)
      AND (OLD.current_session_id IS NOT NEW.current_session_id OR m.branch_id<>'');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER inbox_membership_update AFTER UPDATE OF project_id,session_mode,created_at ON sessions
WHEN OLD.project_id IS NOT NEW.project_id OR OLD.created_at IS NOT NEW.created_at OR OLD.session_mode IS NOT NEW.session_mode BEGIN
    INSERT INTO inbox_event SELECT 'ci',url,NEW.project_id FROM pr WHERE session_id=NEW.id AND ci_state<>'unknown'
      AND (OLD.project_id IS NOT NEW.project_id OR OLD.created_at IS NOT NEW.created_at);
    INSERT INTO inbox_event SELECT 'automation',m.id,NEW.project_id
    FROM conversation_messages m JOIN conversations c ON c.id=m.conversation_id
    WHERE c.current_session_id=NEW.id AND NEW.session_mode='chat' AND m.origin='automation'
      AND m.authored_by_user=0 AND (m.branch_id='' OR m.branch_id=c.active_branch_id);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER inbox_membership_update;
DROP TRIGGER inbox_conversation_update;
DROP TRIGGER inbox_message_delete;
DROP TRIGGER inbox_message_update;
DROP TRIGGER inbox_message_insert;
DROP TRIGGER inbox_ci_delete;
DROP TRIGGER inbox_ci_update;
DROP TRIGGER inbox_ci_insert;
DROP TRIGGER inbox_notice_delete;
DROP TRIGGER inbox_notice_update;
DROP TRIGGER inbox_notice_insert;
DROP TRIGGER inbox_session_delete;
DROP TRIGGER inbox_session_update;
DROP TRIGGER inbox_session_insert;
DROP TRIGGER inbox_event_version;
DROP VIEW inbox_event;
DROP TABLE inbox_versions;
DROP TABLE inbox_clock;
