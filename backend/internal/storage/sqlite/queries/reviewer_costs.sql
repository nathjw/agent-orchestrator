-- name: TaskReportedReviewTranscriptCosts :many
SELECT b.harness,b.review_id,b.native_id,CAST(SUM(e.cost_nanos)/1000000000.0 AS REAL) AS amount
FROM review_usage_bindings b CROSS JOIN review_reported_cost_events e ON b.id=e.binding_id
WHERE b.review_id IN (SELECT value FROM json_each(sqlc.arg(reviews)))
GROUP BY b.harness,b.review_id,b.native_id;
