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

-- The stack endpoint guards only the requested PR. Earlier readiness
-- observations do not prove which other layers the provider actually landed.
-- name: FinishAOMerge :exec
UPDATE ao_merge_actions SET
    response=CASE WHEN CAST(sqlc.arg(outcome) AS TEXT)='merged' AND ao_merge_actions.number<>sqlc.arg(target_number)
        THEN 'unknown' ELSE sqlc.arg(outcome) END,
    receipt_commit=sqlc.arg(receipt_commit), receipt_at=sqlc.arg(receipt_at),
    confirmation=(SELECT COALESCE(MAX(confirmation),0)+1 FROM ao_merge_actions)
WHERE ao_merge_actions.attempt=sqlc.arg(attempt) AND ao_merge_actions.response='intent';

-- name: CompleteAOMerge :exec
UPDATE ao_merge_actions SET merge_commit=sqlc.arg(merge_commit), merged_at_provider=sqlc.arg(merged_at_provider),
    target_branch=sqlc.arg(target_branch), branch_digest=sqlc.arg(branch_digest)
WHERE id=sqlc.arg(id) AND response='merged' AND merge_commit=''
    AND (receipt_commit='' OR receipt_commit=sqlc.arg(merge_commit));

-- name: InterruptAOMerges :exec
UPDATE ao_merge_actions SET response='unknown',
    confirmation=(SELECT COALESCE(MAX(confirmation),0)+1 FROM ao_merge_actions)
WHERE ao_merge_actions.response='intent';

-- Reserve a bounded batch before I/O, including across daemon restarts.
-- Retry after 10, 20, 40, ... seconds, capped at five minutes.
-- name: ClaimAOMergeReads :many
UPDATE ao_merge_actions SET reads=reads+1,
    retry_at=CAST(sqlc.arg(now_sec) AS INTEGER)+MIN(300,10 << MIN(reads,5))
WHERE ao_merge_actions.id IN (
    SELECT a.id FROM ao_merge_actions a WHERE a.response='merged' AND a.merge_commit=''
        AND a.retry_at<=sqlc.arg(now_sec) AND (CAST(sqlc.arg(attempt_id) AS TEXT)='' OR a.attempt=sqlc.arg(attempt_id))
    ORDER BY a.retry_at,a.id LIMIT 16
) RETURNING id,repository,pr_url,number,head,reads;

-- name: AOMergeHead :one
SELECT CAST(COALESCE(MAX(sequence),0) AS INTEGER) FROM ao_merge_events WHERE repository=?;

-- name: AOMergeEvents :many
SELECT e.sequence,a.confirmation,e.occurred_at,e.merge_commit,a.id,a.number,a.pr_url,a.target_branch,a.branch_digest,a.title,a.action,a.layer,a.automation_origin
FROM ao_merge_events e JOIN ao_merge_actions a ON a.id=e.action_id
WHERE e.repository=? AND e.sequence>? ORDER BY e.sequence LIMIT ?;
