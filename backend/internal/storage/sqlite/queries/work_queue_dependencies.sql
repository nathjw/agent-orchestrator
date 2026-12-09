-- name: ClearWorkQueueDependencies :exec
DELETE FROM work_queue_dependencies WHERE item_id=?;

-- name: InsertWorkQueueDependency :exec
INSERT INTO work_queue_dependencies(item_id,dependency_id) VALUES(?,?);

-- name: WorkQueueDependencyReaches :one
WITH RECURSIVE reachable(id) AS (
 SELECT id FROM work_queue_items WHERE id=sqlc.arg(dependency_id)
 UNION
 SELECT d.dependency_id FROM work_queue_dependencies d JOIN reachable r ON d.item_id=r.id
)
SELECT EXISTS(SELECT 1 FROM reachable WHERE id=sqlc.arg(item_id));

-- name: ListWorkQueueRelations :many
SELECT d.item_id AS owner_id, 'dependency' AS direction, i.id, i.title, i.lane_id, i.state, i.outcome, i.draft
FROM work_queue_dependencies d JOIN work_queue_items i ON i.id=d.dependency_id
WHERE d.item_id IN (SELECT value FROM json_each(sqlc.arg(item_ids)))
UNION ALL
SELECT d.dependency_id AS owner_id, 'dependent' AS direction, i.id, i.title, i.lane_id, i.state, i.outcome, i.draft
FROM work_queue_dependencies d JOIN work_queue_items i ON i.id=d.item_id
WHERE d.dependency_id IN (SELECT value FROM json_each(sqlc.arg(item_ids)))
ORDER BY owner_id,direction,id;

-- name: WorkQueueDeletionBlockedByDependents :one
SELECT EXISTS(
 SELECT 1 FROM work_queue_items i
 WHERE i.id=sqlc.arg(id) AND i.project_id=sqlc.arg(project_id)
  AND i.state='pending' AND i.revision=sqlc.arg(revision)
  AND EXISTS(SELECT 1 FROM work_queue_dependencies d WHERE d.dependency_id=i.id)
);
