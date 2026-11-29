-- +goose Up
-- Outgoing rows are projections in the existing activity timeline, not a second
-- delivery ledger. Source mutations and CDC stay in the same SQLite transaction.
-- No backfill: older sends did not capture the sender's exact conversation.

-- +goose StatementBegin
CREATE TRIGGER outgoing_coordination_work_insert AFTER INSERT ON coordination_work_requests
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (json_extract(NEW.message_metadata_json, '$.sender.sessionId') IS NOT NULL OR NEW.caller_session_id <> NEW.target_session_id) AND (NEW.caller_session_id) <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.caller_session_id) ORDER BY scope = 'project' DESC,
         created_at DESC, id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('work:' || NEW.id));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('work:' || NEW.id), id, latest_sequence, 'ao_action', CASE (CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'coordination_work', 'sourceId', ('work:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', COALESCE(json_extract(NEW.payload_json, '$.message'), json_extract(NEW.payload_json,
         '$.spawn.prompt'), ''), 'deliveryMode', NEW.operation, 'state', CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END,
         'acceptedAt', NEW.accepted_at, 'recordedAt', NULL, 'requestId', NEW.id, 'notificationPolicy',
         COALESCE(NULLIF(json_extract(NEW.payload_json, '$.notificationPolicy'), ''), 'none'),
         'diagnostic', CASE WHEN NEW.accepted_at IS NULL THEN substr(NEW.error_message,
         1, 1000) ELSE '' END), 'ao-outgoing:' || ('work:' || NEW.id), NEW.created_at,
         NEW.updated_at
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.caller_session_id) ORDER BY scope = 'project' DESC,
         created_at DESC, id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('work:' || NEW.id));
    UPDATE conversation_activities SET status = CASE (CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'coordination_work', 'sourceId', ('work:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', COALESCE(json_extract(NEW.payload_json, '$.message'), json_extract(NEW.payload_json,
         '$.spawn.prompt'), ''), 'deliveryMode', NEW.operation, 'state', CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END,
         'acceptedAt', NEW.accepted_at, 'recordedAt', NULL, 'requestId', NEW.id, 'notificationPolicy',
         COALESCE(NULLIF(json_extract(NEW.payload_json, '$.notificationPolicy'), ''), 'none'),
         'diagnostic', CASE WHEN NEW.accepted_at IS NULL THEN substr(NEW.error_message,
         1, 1000) ELSE '' END), updated_at = NEW.updated_at, revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('work:' || NEW.id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'coordination_work', 'sourceId',
         ('work:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json), 'text',
         COALESCE(json_extract(NEW.payload_json, '$.message'), json_extract(NEW.payload_json,
         '$.spawn.prompt'), ''), 'deliveryMode', NEW.operation, 'state', CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END,
         'acceptedAt', NEW.accepted_at, 'recordedAt', NULL, 'requestId', NEW.id, 'notificationPolicy',
         COALESCE(NULLIF(json_extract(NEW.payload_json, '$.notificationPolicy'), ''), 'none'),
         'diagnostic', CASE WHEN NEW.accepted_at IS NULL THEN substr(NEW.error_message,
         1, 1000) ELSE '' END)
      AND (json_extract(detail_json, '$.state') NOT IN ('sent', 'recorded') OR (CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END) IN ('sent',
         'recorded'));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_coordination_work_update AFTER UPDATE ON coordination_work_requests
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (json_extract(NEW.message_metadata_json, '$.sender.sessionId') IS NOT NULL OR NEW.caller_session_id <> NEW.target_session_id) AND (NEW.caller_session_id) <> '' ELSE 0 END
BEGIN
    UPDATE conversation_activities SET status = CASE (CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'coordination_work', 'sourceId', ('work:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', COALESCE(json_extract(NEW.payload_json, '$.message'), json_extract(NEW.payload_json,
         '$.spawn.prompt'), ''), 'deliveryMode', NEW.operation, 'state', CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END,
         'acceptedAt', NEW.accepted_at, 'recordedAt', NULL, 'requestId', NEW.id, 'notificationPolicy',
         COALESCE(NULLIF(json_extract(NEW.payload_json, '$.notificationPolicy'), ''), 'none'),
         'diagnostic', CASE WHEN NEW.accepted_at IS NULL THEN substr(NEW.error_message,
         1, 1000) ELSE '' END), updated_at = NEW.updated_at, revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('work:' || NEW.id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'coordination_work', 'sourceId',
         ('work:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json), 'text',
         COALESCE(json_extract(NEW.payload_json, '$.message'), json_extract(NEW.payload_json,
         '$.spawn.prompt'), ''), 'deliveryMode', NEW.operation, 'state', CASE WHEN NEW.accepted_at IS NOT NULL THEN 'sent' WHEN NEW.outcome = 'delivery_unknown' THEN 'unconfirmed' WHEN NEW.outcome = 'completed' THEN 'unconfirmed' WHEN NEW.phase = 'finished' THEN 'failed' ELSE 'pending' END,
         'acceptedAt', NEW.accepted_at, 'recordedAt', NULL, 'requestId', NEW.id, 'notificationPolicy',
         COALESCE(NULLIF(json_extract(NEW.payload_json, '$.notificationPolicy'), ''), 'none'),
         'diagnostic', CASE WHEN NEW.accepted_at IS NULL THEN substr(NEW.error_message,
         1, 1000) ELSE '' END);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_conversation_message_insert AFTER INSERT ON conversation_messages
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (NEW.role = 'user' AND NEW.authored_by_user = 0 AND json_extract(NEW.message_metadata_json,
         '$.emitter.kind') = 'session' AND NOT EXISTS (SELECT 1 FROM coordination_work_requests WHERE id = json_extract(NEW.message_metadata_json,
         '$.requestId'))) AND (json_extract(NEW.message_metadata_json, '$.sender.sessionId')) <> ''
         AND COALESCE(json_extract(NEW.message_metadata_json, '$.recipient.sessionId'), '') <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.message_metadata_json,
         '$.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC, id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)), id, latest_sequence, 'ao_action', CASE ('sent') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'conversation_message', 'sourceId', ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)), 'messageMetadata', json(NEW.message_metadata_json), 'text', NEW.text,
         'deliveryMode', 'queue', 'state', 'sent', 'acceptedAt', NEW.created_at, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'messageId', NEW.id, 'clientMessageId',
         NEW.client_message_id, 'content', NEW.delivery_content_json), 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)), NEW.created_at, NEW.updated_at
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.message_metadata_json,
         '$.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC, id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)));
    UPDATE conversation_activities SET status = CASE ('sent') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'conversation_message', 'sourceId', ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)), 'messageMetadata', json(NEW.message_metadata_json), 'text', NEW.text,
         'deliveryMode', 'queue', 'state', 'sent', 'acceptedAt', NEW.created_at, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'messageId', NEW.id, 'clientMessageId',
         NEW.client_message_id, 'content', NEW.delivery_content_json), updated_at = NEW.updated_at,
         revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)) AND detail_json <> json_object('version', 1, 'action', 'message.outgoing',
         'sourceKind', 'conversation_message', 'sourceId', ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || COALESCE(NULLIF(NEW.client_message_id,
         ''), NEW.id)), 'messageMetadata', json(NEW.message_metadata_json), 'text', NEW.text,
         'deliveryMode', 'queue', 'state', 'sent', 'acceptedAt', NEW.created_at, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'messageId', NEW.id, 'clientMessageId',
         NEW.client_message_id, 'content', NEW.delivery_content_json)
      AND (json_extract(detail_json, '$.state') NOT IN ('sent', 'recorded') OR ('sent') IN ('sent', 'recorded'));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_steer_delivery_insert AFTER INSERT ON conversation_steer_deliveries
WHEN CASE WHEN json_valid(NEW.request_json) THEN json_valid(json_extract(NEW.request_json,
         '$.messageMetadata')) AND json_extract(json_extract(NEW.request_json, '$.messageMetadata'),
         '$.version') = 1 AND (json_extract(NEW.request_json, '$.messageMetadata.emitter.kind') = 'session' AND NOT EXISTS (SELECT 1 FROM coordination_work_requests WHERE id = json_extract(NEW.request_json,
         '$.messageMetadata.requestId'))) AND (json_extract(NEW.request_json, '$.messageMetadata.sender.sessionId')) <> ''
         AND COALESCE(json_extract(NEW.request_json, '$.messageMetadata.recipient.sessionId'), '') <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.request_json,
         '$.messageMetadata.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC,
         id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json, '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), id,
         latest_sequence, 'ao_action', CASE (CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'steer_delivery', 'sourceId', ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(json_extract(NEW.request_json, '$.messageMetadata')), 'text', COALESCE(json_extract(NEW.request_json,
         '$.text'), ''), 'deliveryMode', 'steer', 'state', CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END,
         'acceptedAt', CASE WHEN NEW.state = 'accepted' THEN NEW.settled_at END, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'clientMessageId', NEW.client_message_id,
         'content', json(NEW.request_json), 'diagnostic', substr(NEW.rejection_message,
         1, 1000)), 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), NEW.created_at,
         COALESCE(NEW.settled_at, NEW.created_at)
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.request_json,
         '$.messageMetadata.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC,
         id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id));
    UPDATE conversation_activities SET status = CASE (CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'steer_delivery', 'sourceId', ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(json_extract(NEW.request_json, '$.messageMetadata')), 'text', COALESCE(json_extract(NEW.request_json,
         '$.text'), ''), 'deliveryMode', 'steer', 'state', CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END,
         'acceptedAt', CASE WHEN NEW.state = 'accepted' THEN NEW.settled_at END, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'clientMessageId', NEW.client_message_id,
         'content', json(NEW.request_json), 'diagnostic', substr(NEW.rejection_message,
         1, 1000)), updated_at = COALESCE(NEW.settled_at, NEW.created_at), revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'steer_delivery', 'sourceId', ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(json_extract(NEW.request_json, '$.messageMetadata')), 'text', COALESCE(json_extract(NEW.request_json,
         '$.text'), ''), 'deliveryMode', 'steer', 'state', CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END,
         'acceptedAt', CASE WHEN NEW.state = 'accepted' THEN NEW.settled_at END, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'clientMessageId', NEW.client_message_id,
         'content', json(NEW.request_json), 'diagnostic', substr(NEW.rejection_message,
         1, 1000))
      AND (json_extract(detail_json, '$.state') NOT IN ('sent', 'recorded') OR (CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END) IN ('sent',
         'recorded'));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_steer_delivery_update AFTER UPDATE ON conversation_steer_deliveries
WHEN CASE WHEN json_valid(NEW.request_json) THEN json_valid(json_extract(NEW.request_json,
         '$.messageMetadata')) AND json_extract(json_extract(NEW.request_json, '$.messageMetadata'),
         '$.version') = 1 AND (json_extract(NEW.request_json, '$.messageMetadata.emitter.kind') = 'session' AND NOT EXISTS (SELECT 1 FROM coordination_work_requests WHERE id = json_extract(NEW.request_json,
         '$.messageMetadata.requestId'))) AND (json_extract(NEW.request_json, '$.messageMetadata.sender.sessionId')) <> ''
         AND COALESCE(json_extract(NEW.request_json, '$.messageMetadata.recipient.sessionId'), '') <> '' ELSE 0 END
BEGIN
    UPDATE conversation_activities SET status = CASE (CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'steer_delivery', 'sourceId', ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(json_extract(NEW.request_json, '$.messageMetadata')), 'text', COALESCE(json_extract(NEW.request_json,
         '$.text'), ''), 'deliveryMode', 'steer', 'state', CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END,
         'acceptedAt', CASE WHEN NEW.state = 'accepted' THEN NEW.settled_at END, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'clientMessageId', NEW.client_message_id,
         'content', json(NEW.request_json), 'diagnostic', substr(NEW.rejection_message,
         1, 1000)), updated_at = COALESCE(NEW.settled_at, NEW.created_at), revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'steer_delivery', 'sourceId', ('delivery:' || length(json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId')) || ':' || json_extract(NEW.request_json,
         '$.messageMetadata.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(json_extract(NEW.request_json, '$.messageMetadata')), 'text', COALESCE(json_extract(NEW.request_json,
         '$.text'), ''), 'deliveryMode', 'steer', 'state', CASE NEW.state WHEN 'accepted' THEN 'sent' WHEN 'rejected' THEN 'failed' ELSE 'unconfirmed' END,
         'acceptedAt', CASE WHEN NEW.state = 'accepted' THEN NEW.settled_at END, 'recordedAt',
         NULL, 'conversationId', NEW.conversation_id, 'clientMessageId', NEW.client_message_id,
         'content', json(NEW.request_json), 'diagnostic', substr(NEW.rejection_message,
         1, 1000));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_progress_activity_insert AFTER INSERT ON conversation_activities
WHEN CASE WHEN json_valid(NEW.detail_json) THEN json_valid(json_extract(NEW.detail_json,
         '$.messageMetadata')) AND json_extract(json_extract(NEW.detail_json, '$.messageMetadata'),
         '$.version') = 1 AND (NEW.kind = 'system' AND json_valid(NEW.detail_json) AND json_extract(NEW.detail_json,
         '$.event') = 'agent.progress') AND (json_extract(NEW.detail_json, '$.messageMetadata.sender.sessionId')) <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.detail_json,
         '$.messageMetadata.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC,
         id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('progress:' || NEW.id));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('progress:' || NEW.id), id, latest_sequence, 'ao_action',
         CASE ('recorded') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'progress_activity', 'sourceId', ('progress:' || NEW.id), 'messageMetadata', json(json_extract(NEW.detail_json,
         '$.messageMetadata')), 'text', json_extract(NEW.detail_json, '$.text'), 'deliveryMode',
         'passive', 'state', 'recorded', 'acceptedAt', NULL, 'recordedAt', NEW.created_at),
         'ao-outgoing:' || ('progress:' || NEW.id), NEW.created_at, NEW.updated_at
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (json_extract(NEW.detail_json,
         '$.messageMetadata.sender.sessionId')) ORDER BY scope = 'project' DESC, created_at DESC,
         id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('progress:' || NEW.id));
    UPDATE conversation_activities SET status = CASE ('recorded') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'progress_activity', 'sourceId', ('progress:' || NEW.id), 'messageMetadata', json(json_extract(NEW.detail_json,
         '$.messageMetadata')), 'text', json_extract(NEW.detail_json, '$.text'), 'deliveryMode',
         'passive', 'state', 'recorded', 'acceptedAt', NULL, 'recordedAt', NEW.created_at),
         updated_at = NEW.updated_at, revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('progress:' || NEW.id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'progress_activity', 'sourceId',
         ('progress:' || NEW.id), 'messageMetadata', json(json_extract(NEW.detail_json,
         '$.messageMetadata')), 'text', json_extract(NEW.detail_json, '$.text'), 'deliveryMode',
         'passive', 'state', 'recorded', 'acceptedAt', NULL, 'recordedAt', NEW.created_at)
      AND (json_extract(detail_json, '$.state') NOT IN ('sent', 'recorded') OR ('recorded') IN ('sent', 'recorded'));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_worker_report_insert AFTER INSERT ON reports
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (1) AND (NEW.session_id) <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.session_id) ORDER BY scope = 'project' DESC,
         created_at DESC, id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('report:' || NEW.id));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('report:' || NEW.id), id, latest_sequence, 'ao_action', CASE (CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'worker_report', 'sourceId', ('report:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', CASE WHEN NEW.message <> '' THEN NEW.message ELSE NEW.note END, 'deliveryMode',
         'report', 'state', CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END,
         'acceptedAt', NEW.acknowledged_at, 'recordedAt', NULL, 'reportId', NEW.id, 'outputsSource',
         NEW.id, 'carrierId', NEW.delivery_batch_id, 'diagnostic', substr(NEW.last_error,
         1, 1000)), 'ao-outgoing:' || ('report:' || NEW.id), NEW.created_at, COALESCE(NEW.acknowledged_at,
         NEW.claimed_at, NEW.created_at)
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.session_id) ORDER BY scope = 'project' DESC, created_at DESC, id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('report:' || NEW.id));
    UPDATE conversation_activities SET status = CASE (CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'worker_report', 'sourceId', ('report:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', CASE WHEN NEW.message <> '' THEN NEW.message ELSE NEW.note END, 'deliveryMode',
         'report', 'state', CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END,
         'acceptedAt', NEW.acknowledged_at, 'recordedAt', NULL, 'reportId', NEW.id, 'outputsSource',
         NEW.id, 'carrierId', NEW.delivery_batch_id, 'diagnostic', substr(NEW.last_error,
         1, 1000)), updated_at = COALESCE(NEW.acknowledged_at, NEW.claimed_at, NEW.created_at),
         revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('report:' || NEW.id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'worker_report', 'sourceId', ('report:' || NEW.id),
         'messageMetadata', json(NEW.message_metadata_json), 'text', CASE WHEN NEW.message <> '' THEN NEW.message ELSE NEW.note END,
         'deliveryMode', 'report', 'state', CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END,
         'acceptedAt', NEW.acknowledged_at, 'recordedAt', NULL, 'reportId', NEW.id, 'outputsSource',
         NEW.id, 'carrierId', NEW.delivery_batch_id, 'diagnostic', substr(NEW.last_error,
         1, 1000))
      AND (json_extract(detail_json, '$.state') NOT IN ('sent', 'recorded') OR (CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END) IN ('sent', 'recorded'));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_worker_report_update AFTER UPDATE ON reports
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (1) AND (NEW.session_id) <> '' ELSE 0 END
BEGIN
    UPDATE conversation_activities SET status = CASE (CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END) WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'worker_report', 'sourceId', ('report:' || NEW.id), 'messageMetadata', json(NEW.message_metadata_json),
         'text', CASE WHEN NEW.message <> '' THEN NEW.message ELSE NEW.note END, 'deliveryMode',
         'report', 'state', CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END,
         'acceptedAt', NEW.acknowledged_at, 'recordedAt', NULL, 'reportId', NEW.id, 'outputsSource',
         NEW.id, 'carrierId', NEW.delivery_batch_id, 'diagnostic', substr(NEW.last_error,
         1, 1000)), updated_at = COALESCE(NEW.acknowledged_at, NEW.claimed_at, NEW.created_at),
         revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('report:' || NEW.id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'worker_report', 'sourceId', ('report:' || NEW.id),
         'messageMetadata', json(NEW.message_metadata_json), 'text', CASE WHEN NEW.message <> '' THEN NEW.message ELSE NEW.note END,
         'deliveryMode', 'report', 'state', CASE WHEN NEW.acknowledged_at IS NOT NULL THEN 'sent' ELSE 'pending' END,
         'acceptedAt', NEW.acknowledged_at, 'recordedAt', NULL, 'reportId', NEW.id, 'outputsSource',
         NEW.id, 'carrierId', NEW.delivery_batch_id, 'diagnostic', substr(NEW.last_error,
         1, 1000));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER outgoing_transition_message_insert AFTER INSERT ON session_interface_transition_messages
WHEN CASE WHEN json_valid(NEW.message_metadata_json) THEN json_valid(NEW.message_metadata_json) AND json_extract(NEW.message_metadata_json,
         '$.version') = 1 AND (NEW.authored_by_user = 0 AND json_extract(NEW.message_metadata_json,
         '$.emitter.kind') = 'session' AND NOT EXISTS (SELECT 1 FROM coordination_work_requests WHERE id = json_extract(NEW.message_metadata_json,
         '$.requestId'))) AND (NEW.sender_session_id) <> ''
         AND COALESCE(json_extract(NEW.message_metadata_json, '$.recipient.sessionId'), '') <> '' ELSE 0 END
BEGIN
    UPDATE conversations SET latest_sequence = latest_sequence + 1, updated_at = NEW.created_at
    WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.sender_session_id) ORDER BY scope = 'project' DESC,
         created_at DESC, id DESC LIMIT 1) AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id));
    INSERT INTO conversation_activities (id, conversation_id, sequence, kind, status, summary, detail_json, provider_item_id, created_at, updated_at)
    SELECT 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id),
         id, latest_sequence, 'ao_action', CASE ('pending') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         'Outgoing message', json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'transition_message', 'sourceId', ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id),
         'messageMetadata', json(NEW.message_metadata_json), 'text', NEW.message, 'deliveryMode',
         'transition', 'state', 'pending', 'acceptedAt', NULL, 'recordedAt', NULL, 'transitionId',
         NEW.transition_id, 'outboxId', NEW.id, 'clientMessageId', NEW.client_message_id),
         'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id),
         NEW.created_at, NEW.created_at
    FROM conversations WHERE id = (SELECT id FROM conversations WHERE current_session_id = (NEW.sender_session_id) ORDER BY scope = 'project' DESC,
         created_at DESC, id DESC LIMIT 1)
      AND NOT EXISTS (SELECT 1 FROM conversation_activities WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id));
    UPDATE conversation_activities SET status = CASE ('pending') WHEN 'sent' THEN 'completed' WHEN 'recorded' THEN 'completed' WHEN 'failed' THEN 'failed' ELSE 'pending' END,
         detail_json = json_object('version', 1, 'action', 'message.outgoing', 'sourceKind',
         'transition_message', 'sourceId', ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id),
         'messageMetadata', json(NEW.message_metadata_json), 'text', NEW.message, 'deliveryMode',
         'transition', 'state', 'pending', 'acceptedAt', NULL, 'recordedAt', NULL, 'transitionId',
         NEW.transition_id, 'outboxId', NEW.id, 'clientMessageId', NEW.client_message_id),
         updated_at = NEW.created_at, revision = revision + 1
    WHERE id = 'ao-outgoing:' || ('delivery:' || length(json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json, '$.recipient.sessionId') || ':' || NEW.client_message_id) AND detail_json <> json_object('version',
         1, 'action', 'message.outgoing', 'sourceKind', 'transition_message', 'sourceId',
         ('delivery:' || length(json_extract(NEW.message_metadata_json, '$.recipient.sessionId')) || ':' || json_extract(NEW.message_metadata_json,
         '$.recipient.sessionId') || ':' || NEW.client_message_id), 'messageMetadata',
         json(NEW.message_metadata_json), 'text', NEW.message, 'deliveryMode', 'transition',
         'state', 'pending', 'acceptedAt', NULL, 'recordedAt', NULL, 'transitionId', NEW.transition_id,
         'outboxId', NEW.id, 'clientMessageId', NEW.client_message_id)
      -- Requeueing is intake, not a new attempt. Preserve native launch evidence
      -- and attempted outcomes so an uncertain write can never become retryable.
      AND json_extract(detail_json, '$.state') = 'pending';
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER outgoing_transition_message_insert;
DROP TRIGGER outgoing_worker_report_update;
DROP TRIGGER outgoing_worker_report_insert;
DROP TRIGGER outgoing_progress_activity_insert;
DROP TRIGGER outgoing_steer_delivery_update;
DROP TRIGGER outgoing_steer_delivery_insert;
DROP TRIGGER outgoing_conversation_message_insert;
DROP TRIGGER outgoing_coordination_work_update;
DROP TRIGGER outgoing_coordination_work_insert;
