-- name: AutomationRepositoryURLs :many
SELECT CAST(repo_origin_url AS TEXT) AS remote FROM projects WHERE archived_at IS NULL AND repo_origin_url<>''
UNION SELECT w.repo_origin_url FROM workspace_repos w JOIN projects p ON p.id=w.project_id WHERE p.archived_at IS NULL AND w.repo_origin_url<>''
UNION SELECT json_extract(config,'$.canonicalRepoURL') FROM projects WHERE archived_at IS NULL AND json_valid(config) AND json_extract(config,'$.canonicalRepoURL')<>''
UNION SELECT 'https://'||pr.host||'/'||pr.repo FROM pr JOIN sessions s ON s.id=pr.session_id JOIN projects p ON p.id=s.project_id WHERE p.archived_at IS NULL AND pr.host<>'' AND pr.repo<>'';

-- name: StartAOMerge :exec
INSERT INTO ao_merge_actions(attempt,repository,number,pr_url,head,target_branch,branch_digest,title,action,layer,started_at,automation_origin)
VALUES(?,?,?,?,?,?,?,?,?,?,?,EXISTS (
    SELECT 1 FROM automation_session_origins WHERE automation_session_origins.session_id=sqlc.arg(owner)
    OR automation_session_origins.session_id=(SELECT pr.session_id FROM pr WHERE pr.url=sqlc.arg(layer_url))
));

-- name: FinishAOMerge :exec
UPDATE ao_merge_actions SET response=?, merge_commit=? WHERE attempt=? AND response='intent';

-- name: CompleteAOMergeCommit :exec
UPDATE ao_merge_actions SET merge_commit=?
WHERE pr_url=? AND head=? AND number=? AND response='merged' AND merge_commit='';

-- name: InterruptAOMerges :exec
UPDATE ao_merge_actions SET response='unknown' WHERE response='intent';

-- name: MissingAOMergeCommits :many
SELECT * FROM ao_merge_actions WHERE response='merged' AND merge_commit='' ORDER BY id;

-- name: AOMergeHead :one
SELECT CAST(COALESCE(MAX(sequence),0) AS INTEGER) FROM ao_merge_events WHERE repository=?;

-- name: AOMergeEvents :many
SELECT e.sequence,e.occurred_at,e.merge_commit,a.id,a.number,a.pr_url,a.target_branch,a.branch_digest,a.title,a.action,a.layer,a.automation_origin
FROM ao_merge_events e JOIN ao_merge_actions a ON a.id=e.action_id
WHERE e.repository=? AND e.sequence>? ORDER BY e.sequence LIMIT ?;
