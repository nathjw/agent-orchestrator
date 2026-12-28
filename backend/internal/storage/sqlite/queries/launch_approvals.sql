-- name: MarkLaunchApprovalPending :exec
INSERT INTO pending_launch_approvals(session_id, harness) VALUES (?, ?);

-- name: LaunchApprovalPending :one
SELECT COUNT(*) FROM pending_launch_approvals WHERE session_id = ? AND harness = ?;

-- name: ClearLaunchApproval :exec
DELETE FROM pending_launch_approvals WHERE session_id = ?;
