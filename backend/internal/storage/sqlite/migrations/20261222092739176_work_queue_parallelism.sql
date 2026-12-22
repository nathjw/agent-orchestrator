-- +goose Up
-- Lanes allow up to two concurrent items by default. Items opt into sharing
-- their lane with any other item, up to the lane's concurrency limit.
ALTER TABLE work_queue_lanes ADD COLUMN max_concurrency INTEGER NOT NULL DEFAULT 2
 CHECK (max_concurrency BETWEEN 1 AND 100);
ALTER TABLE work_queue_items ADD COLUMN parallelisable BOOLEAN NOT NULL DEFAULT FALSE;

-- Several items may share a lane, but unflagged items still cannot overlap
-- another unflagged active item. Capacity is enforced by the scheduler claim
-- and by the triggers below as a defensive database invariant.
DROP INDEX queue_one_active_per_lane;
CREATE UNIQUE INDEX queue_unflagged_active_per_lane ON work_queue_items(lane_id)
 WHERE state='in_progress' AND parallelisable=FALSE;

-- +goose StatementBegin
CREATE TRIGGER work_queue_lane_concurrency_insert BEFORE INSERT ON work_queue_items
WHEN NEW.state='in_progress' AND
 (SELECT COUNT(*) FROM work_queue_items a WHERE a.lane_id=NEW.lane_id AND a.state='in_progress')
 >= COALESCE((SELECT max_concurrency FROM work_queue_lanes WHERE id=NEW.lane_id),1)
BEGIN
 SELECT RAISE(ABORT,'work queue lane concurrency exceeded');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_queue_lane_concurrency_update BEFORE UPDATE OF state ON work_queue_items
WHEN NEW.state='in_progress' AND OLD.state<>'in_progress' AND
 (SELECT COUNT(*) FROM work_queue_items a WHERE a.lane_id=NEW.lane_id AND a.state='in_progress' AND a.id<>NEW.id)
 >= COALESCE((SELECT max_concurrency FROM work_queue_lanes WHERE id=NEW.lane_id),1)
BEGIN
 SELECT RAISE(ABORT,'work queue lane concurrency exceeded');
END;
-- +goose StatementEnd

DROP VIEW work_queue_start_candidates;
-- Keep the two PR-review policy settings exposed so the cheap read and atomic
-- UPDATE use exactly the same lane-head and concurrency rules.
CREATE VIEW work_queue_start_candidates AS
SELECT i.id, i.project_id, i.position, i.created_at, policy.pr_review_enabled
FROM work_queue_items i
JOIN project_work_queues q ON q.project_id=i.project_id
JOIN work_queue_lanes l ON l.id=i.lane_id
CROSS JOIN (SELECT 0 AS pr_review_enabled UNION ALL SELECT 1) policy
WHERE q.running=TRUE AND l.paused=FALSE AND i.state='pending' AND i.draft=FALSE AND i.error=''
 AND NOT EXISTS(SELECT 1 FROM work_queue_items a WHERE a.project_id=i.project_id AND a.phase='starting')
 AND (SELECT COUNT(*) FROM work_queue_items a WHERE a.lane_id=i.lane_id AND a.state='in_progress') < l.max_concurrency
 AND (i.parallelisable=TRUE OR NOT EXISTS(SELECT 1 FROM work_queue_items a
    WHERE a.lane_id=i.lane_id AND a.state='in_progress' AND a.parallelisable=FALSE))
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
DROP TRIGGER work_queue_lane_concurrency_update;
DROP TRIGGER work_queue_lane_concurrency_insert;
DROP INDEX queue_unflagged_active_per_lane;
CREATE UNIQUE INDEX queue_one_active_per_lane ON work_queue_items(lane_id) WHERE state='in_progress';
ALTER TABLE work_queue_items DROP COLUMN parallelisable;
ALTER TABLE work_queue_lanes DROP COLUMN max_concurrency;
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
