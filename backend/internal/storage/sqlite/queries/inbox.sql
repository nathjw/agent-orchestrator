-- Discover candidates from pending facts, never from the loaded session page.
-- A Planning acceptance covers every delivery in the current task revision.
-- name: InboxAttention :many
WITH interactions AS (
 SELECT c.current_session_id AS agent,a.kind,a.id,a.request_id
 FROM conversation_activities a JOIN conversations c ON c.id=a.conversation_id
 WHERE a.status='pending' AND a.kind IN ('user_input','approval')
 AND c.scope IN ('session','project') AND c.current_session_id IS NOT NULL
 AND c.id=(SELECT current.id FROM conversations current WHERE current.current_session_id=c.current_session_id
 ORDER BY current.scope='project' DESC,current.created_at DESC,current.id DESC LIMIT 1)
 AND (a.turn_id IS NULL OR EXISTS (SELECT 1 FROM conversation_turns turn WHERE turn.id=a.turn_id
 AND turn.state='running' AND turn.rolled_back_at IS NULL AND turn.handled_by_session_id=c.current_session_id))
 AND (a.branch_id='' OR a.branch_id=c.active_branch_id)
), candidates AS (
 SELECT r.root AS agent, c.status AS kind, c.effect_key AS ref, r.id AS run, c.revision AS revision
 FROM workflow_commands c JOIN workflow_runs r ON r.id=c.run_id
 JOIN workflow_owners o ON o.root=r.root AND o.run_id=r.id AND o.executor='engine'
 JOIN task_workflows t ON t.task_id=r.root AND t.epoch=r.epoch
 WHERE c.status IN ('gate','inspection') AND r.active=1 AND (c.superseded=0 OR c.status='inspection')
 UNION ALL
 SELECT p.task_id,'planning',p.id,'',t.revision FROM planning_results p
 JOIN task_workflows t ON t.task_id=p.task_id AND t.epoch=p.epoch
 WHERE p.presentation_only=0 AND t.lifecycle='open'
 AND p.id=(SELECT d.id FROM planning_results d WHERE d.task_id=p.task_id AND d.epoch=p.epoch
 AND d.presentation_only=0 ORDER BY d.delivered_at DESC,d.id DESC LIMIT 1)
 UNION ALL
 SELECT agent,kind,id,'',0 FROM interactions
 WHERE request_id='' OR id=(SELECT max(i.id) FROM interactions i WHERE i.agent=interactions.agent AND i.request_id=interactions.request_id)
 UNION ALL
 SELECT s.id,CASE WHEN s.provision_state='failed' THEN 'setup' ELSE s.activity_state END,s.id,'',0
 FROM sessions s WHERE (s.activity_state IN ('waiting_input','blocked') OR s.provision_state='failed')
 AND NOT EXISTS(SELECT 1 FROM interactions i WHERE i.agent=s.id)
 AND NOT EXISTS(SELECT 1 FROM work_queue_items w WHERE w.lead_session_id<>'' AND w.lead_session_id=s.id AND w.phase='blocked')
 UNION ALL
 SELECT task_id,'cost',task_id,'',revision FROM task_cost_limits WHERE reached=1
 UNION ALL
 SELECT task_id,'recovery',id,'',revision FROM task_operations WHERE phase='recovery_required'
 UNION ALL
 SELECT n.session_id,'merge',n.pr_url,'',p.number FROM notifications n
 JOIN pr p ON p.url=n.pr_url AND p.session_id=n.session_id
 LEFT JOIN task_auto_merge m ON m.task_id=n.session_id
 WHERE n.type='ready_to_merge' AND n.resolved_at IS NULL AND p.pr_state='open'
 AND COALESCE((SELECT json_extract(w.settings_json,'$.autoMerge') FROM work_queue_items w
 WHERE w.lead_session_id<>'' AND w.lead_session_id=n.session_id ORDER BY w.created_at DESC LIMIT 1),m.enabled,0)=0
 UNION ALL
 SELECT s.id,'review',p.url,'',p.number FROM pr p JOIN sessions s ON s.id=p.session_id
 WHERE p.pr_state='open' AND p.review_decision='changes_requested' AND s.auto_inject_review=0
)
SELECT CAST(COALESCE(s.project_id,'') AS TEXT) AS project,root.id AS task,root.created_at AS created,
 s.id AS agent_id,s.created_at AS agent_created,s.session_mode,
 CAST(substr(COALESCE(NULLIF(root.display_name,''),NULLIF(root.issue_id,''),root.id),1,140) AS TEXT) AS title,
 CAST(x.kind AS TEXT) AS category,CAST(x.ref AS TEXT) AS reference,CAST(x.run AS TEXT) AS run_id,
 CAST(x.revision AS INTEGER) AS revision, p.delivered_at,t.delivery_after
FROM candidates x JOIN sessions s ON s.id=x.agent
 JOIN sessions root ON root.id=COALESCE(s.task_parent_id,s.id) AND root.project_id IS s.project_id
 LEFT JOIN projects j ON j.id=s.project_id
 LEFT JOIN task_workflows t ON t.task_id=root.id
 LEFT JOIN planning_results p ON x.kind='planning' AND p.id=x.ref
WHERE j.archived_at IS NULL AND s.is_terminated=0 AND root.is_terminated=0 AND s.task_agent_archived=0
 AND (t.lifecycle='open' OR root.kind='orchestrator')
 AND (x.kind NOT IN ('approval','user_input') OR s.session_mode='chat')
 AND (x.kind NOT IN ('approval','user_input','waiting_input','blocked') OR (
 s.task_agent_locked=0 AND s.task_agent_stop_pending=0
 AND NOT EXISTS(SELECT 1 FROM cooperative_pauses cp WHERE cp.target_session_id IN (s.id,root.id)
  AND (cp.state NOT IN ('resumed','cancelled') OR cp.published_state<>cp.state))
 AND NOT EXISTS(SELECT 1 FROM work_queue_items w JOIN project_work_queues queue ON queue.project_id=w.project_id
  WHERE w.lead_session_id<>'' AND w.lead_session_id=root.id AND w.state='in_progress'
  AND (w.phase IN ('paused','stopping') OR w.cancel_requested=1 OR queue.running=0))
 AND NOT EXISTS(SELECT 1 FROM coordination_work_requests job JOIN workflow_commands cmd ON cmd.agent_request=job.id
  WHERE job.target_session_id=s.id AND job.caller_session_id=s.task_parent_id AND job.wake_suppressed)))
 AND (x.kind<>'planning' OR root.task_type='planning')
 AND (x.kind IN ('cost','recovery') OR (
 NOT EXISTS (SELECT 1 FROM task_cost_holds h WHERE h.task_id=root.id)
 AND NOT EXISTS (SELECT 1 FROM task_operations op WHERE op.task_id=root.id AND op.phase NOT IN ('succeeded','failed','cancelled'))))
ORDER BY project,task,category,reference LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: InboxBlockers :many
WITH blocked AS (
 SELECT w.id FROM work_queue_items w WHERE (w.error<>'' OR w.phase='blocked') AND w.draft=0
 AND (w.phase IN ('pending','blocked') OR (w.phase='stopping' AND w.runtime_failures>=3)
 OR (w.outcome='completed' AND w.followup_failure_revision>0))
 UNION
 SELECT d.item_id FROM work_queue_dependencies d JOIN work_queue_items required ON required.id=d.dependency_id
 JOIN work_queue_items pending ON pending.id=d.item_id
 WHERE required.outcome='cancelled' AND pending.state='pending' AND pending.draft=0
)
SELECT w.project_id,w.id,w.title,w.revision,w.created_at,'item' AS category
FROM blocked b JOIN work_queue_items w ON w.id=b.id JOIN projects j ON j.id=w.project_id
WHERE j.archived_at IS NULL
UNION ALL
SELECT g.project_id,g.id,g.name,g.revision,j.registered_at,'group_cost' FROM task_groups g
JOIN projects j ON j.id=g.project_id WHERE j.archived_at IS NULL AND g.retired=0 AND (g.cost_held OR g.resume_required)
UNION ALL
SELECT q.project_id,q.project_id,'Queue',q.revision,q.created_at,'queue' FROM project_work_queues q
JOIN projects j ON j.id=q.project_id WHERE j.archived_at IS NULL AND q.error<>''
ORDER BY 1,2 LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- Activity combines durable notifications with recent session and CI updates.
-- Limit each source before merging. The client never needs the transcript.
-- name: InboxActivity :many
WITH recent AS (
 SELECT s.id AS agent,s.id AS ref,s.updated_at AS stamp,s.activity_state AS kind,'' AS url,'' AS label,'' AS seen
 FROM sessions s WHERE s.project_id IS NULLIF(CAST(sqlc.arg(project) AS TEXT),'')
 ORDER BY s.updated_at DESC,s.id LIMIT sqlc.arg(window_size)
), checks AS (
 SELECT p.session_id AS agent,p.url AS ref,p.updated_at AS stamp,'ci_'||p.ci_state AS kind,p.url AS url,p.title AS label,'' AS seen
 FROM pr p JOIN sessions s ON s.id=p.session_id
 WHERE s.project_id IS NULLIF(CAST(sqlc.arg(project) AS TEXT),'') AND p.ci_state<>'unknown'
 ORDER BY p.updated_at DESC,p.url LIMIT sqlc.arg(window_size)
), automation AS (
 SELECT s.id AS agent,m.id AS ref,m.created_at AS stamp,'automation' AS kind,'' AS url,'' AS label,'' AS seen
 FROM conversation_messages m JOIN conversations c ON c.id=m.conversation_id
 JOIN sessions s ON s.id=c.current_session_id
 WHERE s.project_id IS NULLIF(CAST(sqlc.arg(project) AS TEXT),'') AND s.session_mode='chat'
 AND m.origin='automation' AND m.authored_by_user=0 AND (m.branch_id='' OR m.branch_id=c.active_branch_id)
 ORDER BY m.created_at DESC,m.id LIMIT sqlc.arg(window_size)
), notices AS (
 SELECT n.session_id,n.id,n.created_at,n.type,n.pr_url,n.title,n.status
 FROM notifications n WHERE n.project_id IS NULLIF(CAST(sqlc.arg(project) AS TEXT),'') AND n.dismissed_at IS NULL
 ORDER BY n.created_at DESC,n.id LIMIT sqlc.arg(window_size)
), activity AS (
 SELECT agent,ref,stamp,kind,url,label,seen FROM recent
 UNION ALL SELECT agent,ref,stamp,kind,url,label,seen FROM checks
 UNION ALL SELECT agent,ref,stamp,kind,url,label,seen FROM automation
 UNION ALL SELECT session_id,id,created_at,type,pr_url,title,status FROM notices
)
SELECT CAST(x.kind AS TEXT) AS category,CAST(x.ref AS TEXT) AS reference,
 CAST(x.url AS TEXT) AS pr_url,CAST(COALESCE(p.number,0) AS INTEGER) AS number,
 CAST(substr(COALESCE(NULLIF(x.label,''),NULLIF(root.display_name,''),root.id,x.ref),1,140) AS TEXT) AS title,
 CAST(x.seen AS TEXT) AS seen, x.stamp,
 CAST(COALESCE(root.id,'') AS TEXT) AS task,root.created_at AS created,CAST(COALESCE(s.id,'') AS TEXT) AS agent_id,
 s.created_at AS agent_created,CAST(COALESCE(s.session_mode,'') AS TEXT) AS session_mode,
 n.source_key
FROM activity x LEFT JOIN sessions s ON s.id=x.agent AND s.project_id IS NULLIF(CAST(sqlc.arg(project) AS TEXT),'')
 LEFT JOIN sessions root ON root.id=COALESCE(s.task_parent_id,s.id)
 LEFT JOIN pr p ON p.url=x.url AND p.session_id=s.id
 LEFT JOIN notifications n ON x.seen<>'' AND n.id=x.ref
ORDER BY x.stamp DESC,x.kind,x.ref LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);
