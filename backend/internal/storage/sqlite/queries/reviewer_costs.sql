-- name: ListReviewUsageBindings :many
SELECT * FROM review_usage_bindings WHERE id > ? ORDER BY id LIMIT ?;

-- name: SetReviewUsageCursor :exec
UPDATE review_usage_bindings SET cursor=? WHERE id=?;

-- name: UpsertReviewReportedCost :exec
INSERT INTO review_reported_cost_events(binding_id,event_key,cost_nanos) VALUES(?,?,?)
ON CONFLICT(binding_id,event_key) DO UPDATE SET cost_nanos=MAX(cost_nanos,excluded.cost_nanos);

-- name: TaskReportedReviewTranscriptCosts :many
SELECT b.harness,b.review_id,b.native_id,CAST(SUM(e.cost_nanos)/1000000000.0 AS REAL) AS amount
FROM review_reported_cost_events e JOIN review_usage_bindings b ON b.id=e.binding_id
JOIN review r ON r.id=b.review_id JOIN sessions s ON s.id=r.session_id
WHERE s.id=sqlc.arg(task_id) OR s.task_parent_id=sqlc.arg(task_id)
GROUP BY b.harness,b.review_id,b.native_id;
