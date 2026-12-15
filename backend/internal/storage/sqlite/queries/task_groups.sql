-- name: ListTaskGroups :many
SELECT * FROM task_groups WHERE project_id=? AND NOT retired ORDER BY name_key,id;

-- name: GetTaskGroup :one
SELECT * FROM task_groups WHERE project_id=? AND id=? AND NOT retired;

-- name: TaskGroupRequest :one
SELECT * FROM task_groups WHERE project_id=? AND request_id=?;

-- name: CreateTaskGroup :one
INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name)
VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING RETURNING *;

-- name: RenameTaskGroup :one
UPDATE OR IGNORE task_groups SET name=?,name_key=?,revision=revision+1
WHERE project_id=? AND id=? AND revision=? AND NOT retired RETURNING *;

-- name: RetireTaskGroup :execrows
UPDATE task_groups SET retired=TRUE,revision=revision+1
WHERE task_groups.project_id=? AND task_groups.id=? AND task_groups.revision=? AND NOT task_groups.retired
AND NOT EXISTS(SELECT 1 FROM task_group_memberships WHERE group_id=task_groups.id)
AND NOT EXISTS(SELECT 1 FROM work_queue_items WHERE task_group_id=task_groups.id);

-- name: SaveTaskMembership :exec
INSERT INTO task_group_memberships(task_id,group_id,joined_by_seed) VALUES(?,?,?)
ON CONFLICT(task_id) DO UPDATE SET
    group_id=excluded.group_id, joined_by_seed=excluded.joined_by_seed,
    prior_revision=revision, revision=max(revision,rolled_back_revision)+1;

-- name: RollbackRelatedTaskJoin :exec
UPDATE task_group_memberships
SET group_id=NULL, joined_by_seed=NULL, rolled_back_revision=revision, revision=prior_revision
WHERE joined_by_seed=?;
