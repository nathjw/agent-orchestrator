-- name: ReserveArtifactOperation :exec
INSERT INTO artifact_operations(session_id, request_id, input_json, turn_id)
VALUES(sqlc.arg(session_id), sqlc.arg(request_id), sqlc.arg(input_json), (
 SELECT t.id FROM conversation_turns t JOIN conversations c ON c.id=t.conversation_id
 JOIN sessions s ON s.id=t.handled_by_session_id
 WHERE t.handled_by_session_id=sqlc.arg(session_id) AND s.session_mode='chat'
 AND t.state='running' AND t.provider_turn_id<>'' AND t.handled_by_review_id IS NULL
 AND c.current_session_id=s.id AND c.active_branch_id=t.branch_id
 AND (NOT s.automation_invocation OR EXISTS(
    SELECT 1 FROM automation_runs r WHERE r.id=s.automation_run_id AND r.chat_turn_id=t.id
    AND r.status IN ('spawning','running') AND NOT r.stop_requested AND r.turn_result=''))
 ORDER BY t.started_at DESC LIMIT 1
)) ON CONFLICT(session_id,request_id) DO NOTHING;

-- name: GetArtifactOperation :one
SELECT * FROM artifact_operations WHERE session_id=? AND request_id=?;

-- name: FinishArtifactOperation :exec
UPDATE artifact_operations SET result_json=sqlc.arg(result_json)
WHERE session_id=sqlc.arg(session_id) AND request_id=sqlc.arg(request_id);

-- name: ArtifactOperationTurn :one
SELECT t.id, t.conversation_id FROM conversation_turns t
JOIN conversations c ON c.id=t.conversation_id JOIN sessions s ON s.id=t.handled_by_session_id
WHERE t.id=sqlc.arg(turn_id) AND t.handled_by_session_id=sqlc.arg(session_id)
AND t.state='running' AND s.session_mode='chat' AND c.current_session_id=s.id
AND c.active_branch_id=t.branch_id
AND (NOT s.automation_invocation OR EXISTS(
    SELECT 1 FROM automation_runs r WHERE r.id=s.automation_run_id AND r.chat_turn_id=t.id
    AND r.status IN ('spawning','running') AND NOT r.stop_requested AND r.turn_result=''));

-- name: LinkRenderArtifact :exec
UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.render.artifact',json(sqlc.arg(reference))),
revision=revision+1, updated_at=sqlc.arg(updated_at)
WHERE provider_item_id=sqlc.arg(provider_item_id) AND kind='system' AND json_extract(detail_json,'$.event')='render'
AND turn_id IN (SELECT id FROM conversation_turns WHERE handled_by_session_id=sqlc.arg(session_id))
AND COALESCE(json_extract(detail_json,'$.render.artifact'),'')<>json(sqlc.arg(reference));
