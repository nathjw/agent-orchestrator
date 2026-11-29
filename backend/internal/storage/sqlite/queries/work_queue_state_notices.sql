-- name: GetWorkQueueStateNotice :one
SELECT * FROM work_queue_state_notices WHERE project_id=?;

-- name: PrepareWorkQueueStateNotice :execrows
UPDATE work_queue_state_notices SET stage=sqlc.arg(stage),request_id=sqlc.arg(request_id),target_session_id=sqlc.arg(target_session_id),message=sqlc.arg(message),published=FALSE
WHERE project_id=sqlc.arg(project_id) AND generation=sqlc.arg(generation) AND stage<sqlc.arg(stage);

-- name: PublishWorkQueueStateNotice :exec
UPDATE work_queue_state_notices SET published=TRUE WHERE project_id=? AND request_id=? AND published=FALSE;
