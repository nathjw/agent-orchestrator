-- name: RecordConversationInputReceipt :exec
INSERT INTO conversation_input_receipts (turn_id, provider_turn_id, accepted_at)
SELECT t.id, t.provider_turn_id, sqlc.arg(accepted_at) FROM conversation_turns t
WHERE t.id = sqlc.arg(turn_id) AND t.provider_turn_id = sqlc.arg(provider_turn_id)
  AND t.provider_turn_id <> ''
ON CONFLICT(turn_id) DO NOTHING;

-- name: RecordDeferredInputReceipt :exec
-- A successful prompt response belongs to the unique live provider binding.
-- Never turn an adopted or historical turn into an input receipt.
INSERT INTO conversation_input_receipts (turn_id, provider_turn_id, accepted_at)
SELECT t.id, t.provider_turn_id, sqlc.arg(accepted_at) FROM conversation_turns t
WHERE t.conversation_id = sqlc.arg(conversation_id)
  AND t.provider_turn_id = sqlc.arg(provider_turn_id) AND t.provider_turn_id <> ''
  AND t.state = 'running' AND t.provider_input_text <> ''
ON CONFLICT(turn_id) DO NOTHING;

-- name: SelectMessageDeliveryEvidence :many
-- Only page-owned messages. Carrier/receipt lookup is indexed even when the
-- carrier lies beyond this page. A source's completion never proves admission.
-- Message creation is immutable enqueue evidence; requested_at encodes mutable queue order.
SELECT m.id, t.state, m.created_at AS queued_at, t.started_at, t.completed_at,
       CASE
           WHEN t.promoted_to_turn_id IS NULL AND t.state = 'running'
               AND t.provider_turn_id <> '' AND t.provider_input_text <> '' THEN 1
           WHEN t.batch_delivery_kind = 'drain' AND carrier.state = 'running'
               AND carrier.provider_turn_id <> '' AND carrier.provider_input_text <> '' THEN 1
           ELSE 0 END AS input_pending,
       t.promoted_to_turn_id, t.batch_delivery_kind, t.batch_delivery_steer_id,
       receipt.accepted_at,
       steer.created_at AS steer_accepted_at,
       sd.created_at AS steer_queued_at, sd.settled_at AS steer_settled_at
FROM conversation_messages m
JOIN conversation_turns t ON t.id = m.turn_id AND t.conversation_id = m.conversation_id
LEFT JOIN conversation_turns carrier ON carrier.id = t.promoted_to_turn_id AND carrier.conversation_id = m.conversation_id
LEFT JOIN conversation_input_receipts receipt ON receipt.turn_id = CASE
    WHEN t.promoted_to_turn_id IS NULL THEN t.id
    WHEN t.batch_delivery_kind = 'drain' THEN carrier.id ELSE NULL END
LEFT JOIN conversation_activities steer ON steer.id = t.batch_delivery_steer_id
    AND steer.conversation_id = m.conversation_id AND steer.kind = 'system' AND steer.status = 'completed'
    AND json_extract(CASE WHEN json_valid(steer.detail_json) THEN steer.detail_json ELSE '{}' END, '$.event') = 'steer'
LEFT JOIN conversation_steer_deliveries sd ON sd.conversation_id = m.conversation_id
    AND sd.activity_id = steer.id AND sd.state = 'accepted'
WHERE m.conversation_id = sqlc.arg(conversation_id)
  AND m.id IN (SELECT CAST(value AS TEXT) FROM json_each(sqlc.arg(message_ids)));

-- name: SelectActivitySteerEvidence :many
SELECT a.id AS activity_id, sd.state, sd.created_at, sd.settled_at,
       source_message.created_at AS source_queued_at
FROM conversation_activities a
LEFT JOIN conversation_steer_deliveries sd ON sd.conversation_id = a.conversation_id AND sd.activity_id = a.id
LEFT JOIN conversation_turns source ON source.conversation_id = a.conversation_id
    AND source.id = json_extract(CASE WHEN json_valid(a.detail_json) THEN a.detail_json ELSE '{}' END, '$.sourceTurnId')
-- Missing or ambiguous native/imported source rows supply no enqueue timestamp.
LEFT JOIN conversation_messages source_message ON source_message.id = (
    SELECT input.id FROM conversation_messages input
    WHERE input.turn_id = source.id AND input.conversation_id = a.conversation_id AND input.role = 'user'
    GROUP BY input.turn_id HAVING COUNT(*) = 1
)
WHERE a.conversation_id = sqlc.arg(conversation_id)
  AND a.id IN (SELECT CAST(value AS TEXT) FROM json_each(sqlc.arg(activity_ids)));

-- name: SelectPresentationReports :many
-- Report IDs are collected from the current page's trusted envelopes, capped at
-- 64 before this query. Output references are bounded; no filesystem is read.
SELECT r.id, r.note, r.message,
       (SELECT json_group_array(json_object('kind', o.kind, 'reference', o.reference, 'label', substr(o.label, 1, 280)))
        FROM (SELECT kind, reference, label FROM report_outputs WHERE report_id = r.id AND length(reference) <= 2048 ORDER BY position LIMIT 16) o) AS outputs,
       (SELECT COUNT(*) > 16 OR COALESCE(MAX(length(reference)), 0) > 2048 OR COALESCE(MAX(length(label)), 0) > 280 FROM report_outputs WHERE report_id = r.id) AS outputs_truncated
FROM reports r
WHERE r.id IN (SELECT CAST(value AS TEXT) FROM json_each(sqlc.arg(report_ids)));
