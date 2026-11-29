-- +goose Up
-- Keep uncertain attempts as evidence, but do not schedule them once their
-- recorded runtime has been replaced. Both dispatch and pending-work gates use
-- this view, before readiness waits or terminal-input admission. Nothing here
-- acknowledges delivery or changes the outgoing activity/diagnostic.
CREATE VIEW pending_session_interface_transition_messages AS
SELECT m.*
FROM session_interface_transition_messages AS m
WHERE m.delivered_at IS NULL
  AND NOT EXISTS (
    SELECT 1
    FROM session_interface_transitions AS t
    JOIN sessions AS s ON s.id = t.session_id
    JOIN conversation_activities AS a
      ON a.id = 'ao-outgoing:delivery:' || length(t.session_id) || ':' || t.session_id || ':' || m.client_message_id
    WHERE t.id = m.transition_id
      AND m.client_message_id <> '' AND m.sender_session_id <> '' AND m.authored_by_user = 0
      -- Match nativeOutgoingAuthor: human and tracked/daemon input must not be
      -- hidden by a colliding delivery key from a different producer.
      AND (
        COALESCE(json_extract(CASE WHEN json_valid(m.message_metadata_json) THEN m.message_metadata_json ELSE '{}' END, '$.version'), 0) = 0
        OR (
          json_extract(CASE WHEN json_valid(m.message_metadata_json) THEN m.message_metadata_json ELSE '{}' END, '$.emitter.kind') = 'session'
          AND COALESCE(json_extract(CASE WHEN json_valid(m.message_metadata_json) THEN m.message_metadata_json ELSE '{}' END, '$.requestId'), '') = ''
        )
      )
      AND a.kind = 'ao_action'
      AND json_extract(a.detail_json, '$.version') = 1
      AND json_extract(a.detail_json, '$.action') = 'message.outgoing'
      AND json_extract(a.detail_json, '$.deliveryMode') = 'native'
      AND json_extract(a.detail_json, '$.state') = 'unconfirmed'
      AND COALESCE(json_extract(a.detail_json, '$.runtimeLaunchId'), '') <> ''
      AND json_extract(a.detail_json, '$.runtimeLaunchId') <> s.runtime_launch_id
      -- Preserve conflicts for the normal send path rather than silently
      -- removing a different caller's content or purpose from pending work.
      AND json_extract(a.detail_json, '$.text') = m.message
      AND json_extract(a.detail_json, '$.messageMetadata.sender.sessionId') = m.sender_session_id
      AND json_extract(a.detail_json, '$.messageMetadata.intent') = COALESCE(NULLIF(m.message_intent, ''), 'unknown')
      AND COALESCE(json_extract(a.detail_json, '$.messageMetadata.summary'), '') = m.message_summary
  );

-- +goose Down
DROP VIEW pending_session_interface_transition_messages;
