-- +goose Up
-- Keep ordinary completed history out of the scheduler's ordered scans.
CREATE INDEX queue_completed_auto_merge ON work_queue_items(project_id,created_at,id)
WHERE state='completed' AND outcome='completed' AND json_extract(settings_json,'$.autoMerge')=TRUE;

CREATE INDEX queue_active_or_failed ON work_queue_items(project_id,created_at,id)
WHERE state='in_progress' OR (state='pending' AND error<>'' AND attempt<>'');

CREATE INDEX queue_pending_starts ON work_queue_items(project_id,lane_id)
WHERE state='pending' AND draft=FALSE AND error='';

-- Expose the two PR-review policy settings so the cheap read and atomic
-- UPDATE use exactly the same lane-head rules for the requested mode.
CREATE VIEW work_queue_start_candidates AS
SELECT i.id, i.project_id, i.position, i.created_at, policy.pr_review_enabled
FROM work_queue_items i
JOIN project_work_queues q ON q.project_id=i.project_id
JOIN work_queue_lanes l ON l.id=i.lane_id
CROSS JOIN (SELECT 0 AS pr_review_enabled UNION ALL SELECT 1) policy
WHERE q.running=TRUE AND l.paused=FALSE AND i.state='pending' AND i.draft=FALSE AND i.error=''
 AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.project_id=i.project_id AND a.phase='starting')
 AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.lane_id=i.lane_id AND a.state='in_progress')
 AND i.id=(
    SELECT h.id FROM work_queue_items h
    WHERE h.project_id=i.project_id AND h.lane_id=i.lane_id AND h.state='pending' AND h.draft=FALSE
     AND (policy.pr_review_enabled OR json_extract(h.settings_json,'$.taskType') IS NOT 'pr_review')
     AND NOT EXISTS(SELECT 1 FROM task_groups g WHERE g.id=h.task_group_id AND (g.cost_held OR g.resume_required))
     AND NOT EXISTS(SELECT 1 FROM work_queue_dependencies d
        JOIN work_queue_items dependency ON dependency.id=d.dependency_id
        WHERE d.item_id=h.id AND (dependency.state<>'completed' OR dependency.outcome<>'completed'))
    ORDER BY h.position,h.created_at,h.id LIMIT 1
 );

-- +goose Down
DROP VIEW work_queue_start_candidates;
DROP INDEX queue_pending_starts;
DROP INDEX queue_active_or_failed;
DROP INDEX queue_completed_auto_merge;
