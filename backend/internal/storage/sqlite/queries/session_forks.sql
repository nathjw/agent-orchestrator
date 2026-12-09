-- name: ListSessionForkSources :many
SELECT fork_session_id, source_session_id FROM session_forks
WHERE fork_session_id IN (SELECT value FROM json_each(sqlc.arg(session_ids)));
