-- name: GetTaskCostLimit :one
SELECT * FROM task_cost_limits WHERE task_id=(SELECT COALESCE(task_parent_id,id) FROM sessions WHERE id=?);

-- name: InsertTaskCostLimit :exec
INSERT INTO task_cost_limits(task_id,max_cost_usd) VALUES(?,?);

-- name: SetTaskCostLimit :exec
INSERT INTO task_cost_limits(task_id,max_cost_usd) VALUES(?,?)
ON CONFLICT(task_id) DO UPDATE SET max_cost_usd=excluded.max_cost_usd,revision=revision+1;

-- name: ListTaskCostLimits :many
SELECT * FROM task_cost_limits WHERE max_cost_usd IS NOT NULL OR reached=1 OR stop_pending=1;

-- name: ObserveTaskCostLimit :one
UPDATE task_cost_limits SET reported_cost_usd=sqlc.arg(cost),
 reached=CASE WHEN max_cost_usd IS NOT NULL AND sqlc.arg(cost)>=max_cost_usd THEN 1 ELSE reached END,
 stop_pending=CASE WHEN reached=0 AND max_cost_usd IS NOT NULL AND sqlc.arg(cost)>=max_cost_usd THEN 1 ELSE stop_pending END,
 revision=CASE WHEN reached=0 AND max_cost_usd IS NOT NULL AND sqlc.arg(cost)>=max_cost_usd THEN revision+1 ELSE revision END
WHERE task_id=sqlc.arg(task_id) RETURNING *;

-- name: ConfirmTaskCostStop :exec
UPDATE task_cost_limits SET stop_pending=0 WHERE task_id=? AND revision=? AND reached=1;

-- name: ClearTaskCostHold :exec
UPDATE task_cost_limits SET reached=0 WHERE task_id=? AND stop_pending=0
 AND (max_cost_usd IS NULL OR reported_cost_usd<max_cost_usd);

-- name: ListHarnessCostSettings :many
SELECT * FROM harness_cost_settings;

-- name: SetHarnessCostSetting :exec
INSERT INTO harness_cost_settings(harness,counts_towards_limit) VALUES(?,?)
ON CONFLICT(harness) DO UPDATE SET counts_towards_limit=excluded.counts_towards_limit;

-- name: TaskCostOwners :many
SELECT s.id, CAST(COALESCE(s.task_parent_id,s.id) AS TEXT) AS root_id, r.id AS review_id
FROM sessions s LEFT JOIN review r ON r.session_id=s.id
WHERE s.id IN (SELECT value FROM json_each(sqlc.arg(roots)))
 OR s.task_parent_id IN (SELECT value FROM json_each(sqlc.arg(roots)));

-- Reported provider counters are cumulative per native conversation. Restores
-- reuse the same counter; source epochs do not represent another charge.
-- name: TaskReportedConversationCosts :many
SELECT samples.harness,
 CAST(COALESCE(NULLIF(branch.provider_conversation_id,''),NULLIF(samples.branch_id,''),samples.conversation_id) AS TEXT) AS native_id,
 samples.owner_kind,samples.owner_id,CAST(COALESCE(MAX(CASE WHEN samples.epoch_known=1 THEN samples.cost END),MAX(samples.cost)) AS REAL) AS amount
FROM conversation_usage_samples samples
LEFT JOIN conversation_branches branch ON branch.id=samples.branch_id
WHERE samples.cost_reported=1 AND samples.currency='USD' AND samples.cost IS NOT NULL
 AND ((samples.owner_kind='session' AND samples.owner_id IN (SELECT value FROM json_each(sqlc.arg(sessions))))
 OR (samples.owner_kind='review' AND samples.owner_id IN (SELECT value FROM json_each(sqlc.arg(reviews)))))
GROUP BY samples.harness,native_id,samples.owner_kind,samples.owner_id
UNION ALL
-- A fresh exchange has a single final reading, independent of the lead's
-- conversation and any review transcript. Its effect is its native identity.
SELECT a.harness,a.effect_key,'workflow',r.root,a.cost_usd
FROM workflow_runs r JOIN workflow_commands c ON c.run_id=r.id
JOIN workflow_reader_receipts a ON a.effect_key=c.effect_key
WHERE r.root IN (SELECT value FROM json_each(sqlc.arg(sessions))) AND a.cost_usd IS NOT NULL;

-- Only prices explicitly reported by a provider qualify. Token-derived pricing
-- has a different pricing_version and is intentionally excluded.
-- name: TaskReportedTranscriptCosts :many
SELECT b.harness,b.session_id,b.native_root_id,CAST(SUM(e.estimated_cost_nanos)/1000000000.0 AS REAL) AS amount
FROM usage_bindings b CROSS JOIN model_usage_events e ON b.id=e.binding_id
WHERE b.session_id IN (SELECT value FROM json_each(sqlc.arg(sessions)))
 AND e.pricing_version GLOB '?*:reported' AND e.estimated_cost_nanos IS NOT NULL
 AND e.pricing_version = b.harness || ':reported'
GROUP BY b.harness,b.session_id,b.native_root_id;
