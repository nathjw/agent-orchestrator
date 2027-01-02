-- name: SaveWorkflowSnapshot :exec
INSERT INTO workflow_snapshots(digest,graph) VALUES(?,?) ON CONFLICT DO NOTHING;

-- name: WorkflowGraph :one
SELECT graph FROM workflow_snapshots WHERE digest=?;

-- name: BindWorkflowOwner :execrows
UPDATE workflow_owners SET executor=sqlc.arg(executor),run_id=sqlc.arg(run_id),assign=0
WHERE root=sqlc.arg(root) AND run_id='' AND ((executor IN ('legacy','simulation') AND sqlc.arg(executor)='simulation') OR
 (executor='engine' AND sqlc.arg(executor)='engine' AND provisioned=1 AND snapshot=sqlc.arg(snapshot)));

-- name: BindQueueWorkflow :execrows
UPDATE work_queue_items SET settings_json=json_set(settings_json,'$.workflowSnapshot',CAST(sqlc.arg(digest) AS TEXT)),revision=revision+1
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND lead_session_id=sqlc.arg(root)
AND state='in_progress' AND phase='running' AND cancel_requested=0 AND pr_cycle=sqlc.arg(cycle)
AND length(CAST(json_set(settings_json,'$.workflowSnapshot',CAST(sqlc.arg(digest) AS TEXT)) AS BLOB))<=65536;

-- name: InsertWorkflowRun :exec
INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?);

-- name: GetWorkflowRun :one
SELECT * FROM workflow_runs WHERE id=?;

-- name: EndedWorkflowCheckpoint :one
SELECT epoch, checkpoint FROM workflow_runs WHERE id=? AND root=? AND snapshot=? AND active=0;

-- name: CurrentWorkflowRun :one
SELECT r.* FROM workflow_runs r JOIN workflow_owners o ON r.root=o.root AND o.run_id=r.id AND o.executor=r.executor
JOIN task_workflows t ON t.task_id=r.root AND t.epoch=r.epoch WHERE r.id=?;

-- name: AdvanceWorkflowRun :execrows
UPDATE workflow_runs SET revision=revision+1,checkpoint=?,blocked=?,active=?,continuation=?,deadline=?,policy=?,
 generation=?,item_revision=?
WHERE id=? AND revision=? AND active=sqlc.arg(expected_active) AND policy=sqlc.arg(expected_policy);

-- name: RecordWorkflowStep :exec
INSERT INTO workflow_history(run_id,revision,source,recorded,policy,evidence,transitions,waits) VALUES(?,?,?,?,?,?,?,?);

-- name: WorkflowSource :one
SELECT revision FROM workflow_history WHERE run_id=? AND source=?;

-- name: WorkflowHistory :many
SELECT * FROM workflow_history WHERE run_id=? ORDER BY revision;

-- name: ReserveWorkflowCommand :exec
INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status)
VALUES(?,?,?,?,?,?,?,?,?);

-- name: WorkflowCommand :one
SELECT * FROM workflow_commands WHERE effect_key=?;

-- name: OpenWorkflowCommands :many
SELECT * FROM workflow_commands WHERE run_id=? AND status NOT IN ('retired','settled') ORDER BY revision,rowid;

-- name: RetireWorkflowCommand :exec
UPDATE workflow_commands SET superseded=1, status=CASE WHEN status IN ('pending','gate') THEN 'retired' ELSE status END
WHERE effect_key=? AND superseded=0;

-- name: ClaimWorkflowCommand :one
UPDATE workflow_commands SET status=sqlc.arg(next_status),expires=sqlc.arg(expires),generation=generation+1
WHERE workflow_commands.effect_key=sqlc.arg(effect_key) AND workflow_commands.generation=sqlc.arg(generation) AND workflow_commands.status=sqlc.arg(status)
AND NOT EXISTS(SELECT 1 FROM workflow_commands c WHERE c.effect_key<>sqlc.arg(effect_key)
 AND c.resource=workflow_commands.resource AND c.resource<>'' AND c.status IN ('claimed','checking','inspection'))
RETURNING *;

-- name: SettleWorkflowCommand :execrows
UPDATE workflow_commands SET status=sqlc.arg(next_status),decision_id=sqlc.narg(decision_id),receipt=sqlc.arg(receipt),expires=0
WHERE effect_key=sqlc.arg(effect_key) AND generation=sqlc.arg(generation) AND status=sqlc.arg(status);

-- name: WorkflowDue :many
SELECT id,root FROM workflow_runs WHERE continuation=1 OR (deadline>0 AND deadline<=sqlc.arg(clock))
OR id IN (SELECT run_id FROM workflow_commands WHERE status='pending' OR
 (status IN ('claimed','checking') AND expires<=sqlc.arg(clock))) ORDER BY id;

-- name: WorkflowTimer :one
SELECT CAST(COALESCE(MIN(due),0) AS INTEGER) FROM (
 SELECT deadline AS due FROM workflow_runs WHERE deadline>0 UNION ALL
 SELECT expires FROM workflow_commands WHERE expires>0);

-- name: SaveWorkflowSignal :exec
INSERT INTO workflow_signals(run_id,signal_key,name,revision,evidence,offered) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING;

-- name: WorkflowSignals :many
SELECT * FROM workflow_signals WHERE run_id=? ORDER BY revision,rowid;

-- name: SetWorkflowOffer :exec
UPDATE workflow_signals SET offered=? WHERE run_id=? AND signal_key=? AND receipt='';

-- name: ConsumeWorkflowOffer :execrows
UPDATE workflow_signals SET receipt=sqlc.arg(receipt),offered=0 WHERE run_id=(
 SELECT r.id FROM workflow_runs r JOIN workflow_owners o ON o.run_id=r.id AND o.root=r.root AND o.executor=r.executor
 JOIN task_workflows t ON t.task_id=r.root AND t.epoch=r.epoch
 JOIN work_queue_items i ON i.id=r.item AND i.lead_session_id=r.root AND i.revision=r.item_revision
 JOIN project_work_queues q ON q.project_id=i.project_id AND q.running=1 AND q.generation=r.generation
 WHERE i.id=sqlc.arg(item) AND i.pr_cycle=r.cycle AND i.cancel_requested=0 AND i.phase='running'
 AND NOT EXISTS(SELECT 1 FROM sessions s WHERE s.id=r.root AND (s.task_agent_locked=1 OR s.task_agent_stop_pending=1 OR s.is_terminated=1))
 AND r.blocked=0 AND r.contract<>'' AND t.lifecycle IN ('open','completed')
 -- An unclaimed final request can follow queue delivery. In-flight work
 -- and any uncertain acceptance must still settle first.
 AND NOT EXISTS(SELECT 1 FROM workflow_commands c WHERE c.run_id=r.id
  AND c.status IN ('pending','gate','claimed','checking','inspection')
  AND NOT (c.status='pending' AND c.final=1 AND c.superseded=0)))
AND offered=1 AND receipt='' AND signal_key=sqlc.arg(signal_key);

-- name: QueueWorkflowOwned :one
SELECT EXISTS(SELECT 1 FROM workflow_runs WHERE item=sqlc.arg(item) AND item<>''
 UNION ALL SELECT 1 FROM work_queue_items WHERE id=sqlc.arg(item) AND COALESCE(json_extract(settings_json,'$.workflowRef'),'')<>'');

-- name: PinWorkflowArtifact :execrows
INSERT INTO workflow_pins(run_id,ref,artifact,session,path,version,sha,content)
SELECT sqlc.arg(run_id),sqlc.arg(ref),a.id,a.session_id,a.path,v.version,v.sha256,CAST(sqlc.arg(content) AS BLOB)
FROM session_artifacts a JOIN session_artifact_versions v ON v.session_id=a.session_id AND v.path=a.path
JOIN sessions s ON s.id=a.session_id
WHERE a.id=sqlc.arg(artifact) AND a.session_id=sqlc.arg(session) AND v.version=sqlc.arg(version)
AND v.sha256=sqlc.arg(sha) AND v.size=sqlc.arg(size) AND COALESCE(s.task_parent_id,s.id)=sqlc.arg(root);

-- name: WorkflowPin :one
SELECT * FROM workflow_pins WHERE run_id=? AND ref=?;

-- name: WorkflowPinMetadata :one
SELECT artifact,session,path,version,sha,CAST(length(content) AS INTEGER) AS size
FROM workflow_pins WHERE run_id=? AND ref=?;

-- name: WorkflowObligations :one
SELECT EXISTS(SELECT 1 FROM workflow_runs r WHERE r.root=sqlc.arg(root) AND
 (r.blocked=1 OR EXISTS(SELECT 1 FROM work_queue_items i WHERE i.id=r.item
 AND i.cancel_requested=1 AND i.state<>'completed')
 OR EXISTS(SELECT 1 FROM workflow_commands c WHERE c.run_id=r.id
 AND c.status IN ('claimed','checking','inspection','pending','gate')
 -- After admission the task operation retains ownership while the
 -- receiver is inspected. An inspection alone cannot admit a new operation.
 AND NOT (c.final=1 AND c.superseded=0 AND c.effect_key=sqlc.arg(request_id)
  AND (c.status='claimed' OR (c.status IN ('checking','inspection') AND EXISTS(
   SELECT 1 FROM task_operations op WHERE op.task_id=r.root AND op.epoch=r.epoch
    AND op.command='complete' AND op.request_id=c.effect_key
    AND op.phase NOT IN ('succeeded','failed','cancelled')
  )))))));

-- name: WorkflowExecutionLocked :one
SELECT EXISTS(SELECT 1 FROM sessions WHERE id=sqlc.arg(root) AND
 (is_terminated=1 OR task_agent_locked=1 OR task_agent_archived=1 OR task_agent_stop_pending=1));

-- name: SelectWorkflow :execrows
UPDATE workflow_owners SET executor='engine',obsolete_agents=0,workflow_ref=?,snapshot=?,item=?,request_id=?,brief=?,provisioned=?
WHERE root=? AND executor='legacy' AND run_id='';

-- name: CommitReadyAutomation :exec
-- Async Chat can become ready before or after the workflow reservation.
-- Whichever transaction finishes last records the completion marker.
UPDATE sessions SET automation_launch_completed=1
WHERE id=? AND automation_run_id IS NOT NULL AND provision_state='ready'
  AND NOT EXISTS (SELECT 1 FROM workflow_owners o
                  WHERE o.root=sessions.id AND o.executor='engine' AND o.provisioned=0);

-- name: ProvisionWorkflow :execrows
UPDATE workflow_owners SET brief=?,assign=?,provisioned=1
WHERE root=? AND executor='engine' AND provisioned=0 AND run_id='';

-- name: ParkQueuedWorkflow :execrows
UPDATE workflow_owners SET assign=0,provisioned=1
WHERE root=? AND executor='engine' AND item<>'' AND provisioned=0 AND run_id='';

-- name: LiveWorkflows :many
SELECT o.* FROM workflow_owners o LEFT JOIN workflow_runs r ON o.run_id=r.id
LEFT JOIN work_queue_items i ON i.id=o.item
WHERE o.executor='engine' AND o.provisioned=1 AND
 (r.id IS NULL OR r.active=1 OR i.state='in_progress' OR EXISTS(
  SELECT 1 FROM workflow_commands c JOIN workflow_runs prior ON prior.id=c.run_id WHERE prior.root=o.root AND prior.executor='engine' AND c.status IN ('claimed','checking','inspection')
 ) OR (r.active=0 AND r.blocked=1 AND EXISTS(
  -- Terminal pre-assignment outcomes have no lead turn to wake queued Chat.
  SELECT 1 FROM conversations v JOIN conversation_turns u ON u.conversation_id=v.id
  WHERE v.current_session_id=o.root AND v.scope='session' AND u.handled_by_session_id=o.root
   AND u.state='queued' AND u.promotion_started_at IS NULL
   AND NOT EXISTS (SELECT 1 FROM conversation_turns started
                   WHERE started.conversation_id=v.id AND started.started_at IS NOT NULL)
 ))) ORDER BY o.root;

-- name: ReleasedWorkflowCycle :one
SELECT EXISTS(SELECT 1 FROM workflow_runs r
 JOIN workflow_signals s ON s.run_id=r.id AND s.receipt<>'' AND s.name=r.contract
 JOIN work_queue_items i ON i.id=r.item AND i.lead_session_id=r.root AND i.pr_cycle=r.cycle
 WHERE r.root=sqlc.arg(root) AND r.item=sqlc.arg(item) AND r.cycle=sqlc.arg(cycle)
 AND r.executor='engine' AND r.snapshot=sqlc.arg(snapshot) AND r.contract='ready'
 AND i.state='completed' AND i.outcome='completed' AND i.cancel_requested=0
 AND json_extract(i.settings_json,'$.workflowSnapshot')=r.snapshot
 AND COALESCE(json_extract(i.settings_json,'$.autoMerge'),0)=0);

-- name: WorkflowHostTask :one
-- Read the current owner and lifecycle together, without loading the
-- command journal, planning outputs or review history for status display.
SELECT sqlc.embed(task_workflows), o.run_id,
    CAST(EXISTS(SELECT 1 FROM task_operations op
        WHERE op.task_id=task_workflows.task_id
          AND op.phase NOT IN ('succeeded','failed','cancelled')) AS BOOLEAN) AS operating
FROM sessions s
JOIN task_workflows ON task_workflows.task_id=COALESCE(s.task_parent_id,s.id)
JOIN workflow_owners o ON o.root=task_workflows.task_id
WHERE s.id=sqlc.arg(session_id);

-- name: WorkflowOwner :one
SELECT o.* FROM workflow_owners o JOIN sessions s ON o.root=COALESCE(s.task_parent_id,s.id)
WHERE s.id=?;

-- name: ReleaseWorkflowCycle :execrows
UPDATE workflow_owners SET run_id='',assign=0
WHERE root=? AND run_id=? AND executor='engine' AND item<>'';

-- name: EndWorkflowCycle :execrows
UPDATE workflow_runs SET active=0,blocked=0,deadline=0,continuation=0
WHERE id=? AND cycle<sqlc.arg(next_cycle) AND executor='engine'
AND NOT EXISTS(SELECT 1 FROM workflow_commands WHERE run_id=workflow_runs.id AND status IN ('claimed','checking','inspection'))
AND EXISTS(SELECT 1 FROM workflow_signals WHERE run_id=workflow_runs.id AND receipt<>'');

-- name: WorkflowSummaryLead :one
SELECT s.task_type, s.provision_state, s.latest_user_prompt_at, s.activity_state,
       s.is_terminated, s.hibernated_at, s.task_agent_locked, s.task_agent_stop_pending,
       CAST(EXISTS(SELECT 1 FROM task_cost_holds WHERE task_id=s.id) AS INTEGER) AS cost_hold,
       CAST(EXISTS(SELECT 1 FROM task_group_memberships m JOIN task_groups g ON g.id=m.group_id
            WHERE m.task_id=s.id AND g.resume_required AND NOT g.cost_held) AS INTEGER) AS group_resume_required
FROM sessions s WHERE s.id=?;

-- name: WorkflowStatus :one
SELECT waits FROM workflow_history WHERE run_id=? ORDER BY revision DESC LIMIT 1;

-- name: WorkflowProblem :exec
UPDATE workflow_owners SET problem=sqlc.arg(problem)
WHERE root=sqlc.arg(root) AND run_id=sqlc.arg(run_id) AND problem<>sqlc.arg(problem);

-- name: SaveWorkflowInput :exec
INSERT INTO workflow_inputs(root,position,path,sha,content) VALUES(?,?,?,?,?);

-- name: WorkflowInputs :many
SELECT path,sha FROM workflow_inputs WHERE root=? ORDER BY position;

-- name: PinWorkflowInputs :exec
INSERT INTO workflow_pins(run_id,ref,artifact,session,path,version,sha,content)
SELECT sqlc.arg(run_id),'input/'||path||'/'||sha,path,root,path,1,sha,content
FROM workflow_inputs WHERE root=sqlc.arg(root)
ON CONFLICT(run_id,ref) DO NOTHING;

-- name: PriorWorkflowReceipt :one
SELECT r.id FROM workflow_runs r JOIN workflow_commands c ON c.run_id=r.id
JOIN task_workflows t ON t.task_id=r.root AND t.epoch>r.epoch
WHERE r.root=? AND r.executor='engine' AND r.active=0
AND c.status IN ('claimed','checking','inspection')
ORDER BY r.epoch,c.revision LIMIT 1;

-- name: RecordWorkflowQueueBlock :execrows
INSERT INTO workflow_queue_blocks(effect_key,item,revision)
SELECT c.effect_key,r.item,r.item_revision FROM workflow_commands c
JOIN workflow_runs r ON r.id=c.run_id AND r.active=1
JOIN workflow_owners o ON o.root=r.root AND o.run_id=r.id
JOIN work_queue_items i ON i.id=r.item AND i.lead_session_id=r.root AND i.pr_cycle=r.cycle
JOIN project_work_queues q ON q.project_id=i.project_id AND q.running=1 AND q.generation=r.generation
WHERE c.effect_key=? AND c.status='claimed' AND c.superseded=0
AND i.id=? AND i.revision=? AND i.revision=r.item_revision AND i.phase='running' AND i.cancel_requested=0;

-- name: BlockWorkflowQueueItem :execrows
UPDATE work_queue_items SET phase='blocked',error=?,revision=revision+1
WHERE id=? AND revision=? AND state='in_progress' AND phase='running' AND cancel_requested=0;

-- name: WorkflowQueueBlocked :one
SELECT EXISTS(SELECT 1 FROM workflow_queue_blocks WHERE effect_key=? AND item=? AND revision=?);

-- name: ReserveWorkflowChatOpening :execrows
INSERT INTO workflow_chat_openings(root,epoch,sender,reserved_at)
SELECT task_id,epoch,sqlc.arg(sender),sqlc.arg(reserved_at) FROM task_workflows WHERE task_id=sqlc.arg(root);

-- name: WorkflowChatOpening :one
SELECT p.* FROM workflow_chat_openings p
JOIN task_workflows t ON t.task_id=p.root AND t.epoch=p.epoch
WHERE p.root=? AND p.withdrawn=0;

-- name: TakeWorkflowChatOpening :one
DELETE FROM workflow_chat_openings
WHERE root=? AND withdrawn=0 AND epoch=(SELECT epoch FROM task_workflows WHERE task_id=workflow_chat_openings.root)
RETURNING reserved_at;

-- name: WorkflowOpeningUnadmitted :one
-- Receipt inspection may outlive the task epoch. This grants no admission.
SELECT EXISTS(SELECT 1 FROM workflow_chat_openings WHERE root=? AND epoch=? AND withdrawn=0);

-- name: RequeueWorkflowChatOpening :execrows
-- The keyed turn consumes the reservation under the same writer lock.
-- Requeue only the live inspection's own dispatch, never an older epoch.
UPDATE coordination_work_requests SET phase='pending', dispatch_started_at=NULL, updated_at=sqlc.arg(now)
WHERE coordination_work_requests.id=sqlc.arg(request_id) AND operation='spawn' AND phase='dispatching'
 AND target_session_id=sqlc.arg(root) AND target_mode='chat' AND accepted_at IS NULL
 AND target_turn_id='' AND dispatch_started_at IS NOT NULL
 AND EXISTS (
  SELECT 1 FROM workflow_owners o
  JOIN workflow_chat_openings p ON p.root=o.root AND p.withdrawn=0 AND p.sender=coordination_work_requests.caller_session_id
  JOIN task_workflows t ON t.task_id=p.root AND t.epoch=p.epoch AND t.lifecycle='open'
  JOIN workflow_runs r ON r.id=o.run_id AND r.root=p.root AND r.epoch=p.epoch AND r.active=1
  JOIN workflow_commands c ON c.run_id=r.id AND c.superseded=0
  JOIN sessions s ON s.id=p.root AND s.session_mode='chat' AND s.is_terminated=0
  WHERE o.root=sqlc.arg(root) AND o.request_id=sqlc.arg(request_id) AND o.executor='engine'
   AND c.effect_key=sqlc.arg(effect_key) AND c.generation=sqlc.arg(generation)
   AND c.status IN ('checking','inspection')
 );

-- name: WorkflowChatDrainPending :one
-- A withdrawn or presentation-only opening has no lead turn to drain the
-- setup queue. Wake it only until the first turn starts. Different writers
-- can timestamp queued input and withdrawal in the opposite order.
SELECT EXISTS(
 SELECT 1 FROM workflow_owners o
 JOIN task_workflows t ON t.task_id=o.root AND t.epoch=1
 LEFT JOIN coordination_work_requests w ON w.id=o.request_id AND w.target_session_id=o.root
 JOIN conversations v ON v.current_session_id=o.root AND v.scope='session'
 JOIN conversation_turns u ON u.conversation_id=v.id AND u.handled_by_session_id=o.root
 WHERE o.root=? AND o.executor='engine'
  AND ((o.obsolete_agents AND o.request_id='' AND o.item='' AND EXISTS(
    SELECT 1 FROM workflow_chat_openings p WHERE p.root=o.root AND p.epoch=t.epoch AND p.withdrawn
  )) OR (NOT o.obsolete_agents AND EXISTS(
    SELECT 1 FROM workflow_commands c JOIN planning_results d ON d.request_id=c.effect_key
    WHERE c.run_id=o.run_id AND c.status='settled' AND c.superseded=0
     AND d.task_id=o.root AND d.epoch=t.epoch
  ) AND (o.request_id='' OR (w.operation='spawn' AND w.target_mode='chat'
    AND w.phase='finished' AND w.outcome='completed'
    AND w.accepted_at IS NULL AND w.dispatch_started_at IS NULL)))
  OR (NOT o.obsolete_agents AND o.request_id='' AND EXISTS(
    SELECT 1 FROM workflow_runs r WHERE r.id=o.run_id AND r.active=0 AND r.blocked=1
  )) OR (w.operation='spawn' AND w.target_mode='chat'
  AND w.phase='finished' AND w.outcome IN ('failed','cancelled','interrupted')
  AND w.accepted_at IS NULL
  AND (w.dispatch_started_at IS NULL OR (w.outcome='interrupted' AND EXISTS(
    SELECT 1 FROM workflow_chat_openings p WHERE p.root=o.root AND p.epoch=t.epoch
     AND p.sender=w.caller_session_id AND p.withdrawn=1)))))
  AND u.state='queued' AND u.promotion_started_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM conversation_turns started
                  WHERE started.conversation_id=v.id AND started.started_at IS NOT NULL)
);

-- name: WithdrawInterruptedWorkflowOpening :execrows
-- The opening is consumed atomically with the keyed Chat turn. A hold can
-- finish dispatch first, even when the original run has since been detached.
UPDATE workflow_chat_openings SET withdrawn=1
WHERE workflow_chat_openings.root=sqlc.arg(root) AND epoch=sqlc.arg(epoch) AND withdrawn=0
 AND EXISTS (
  SELECT 1 FROM workflow_owners o
  JOIN coordination_work_requests w ON w.id=o.request_id AND w.target_session_id=o.root
  WHERE o.root=workflow_chat_openings.root AND o.executor='engine'
   AND w.id=sqlc.arg(request_id) AND w.caller_session_id=workflow_chat_openings.sender
   AND w.operation='spawn' AND w.target_mode='chat'
   AND w.phase='finished' AND w.outcome='interrupted'
   AND w.dispatch_started_at IS NOT NULL AND w.accepted_at IS NULL AND w.target_turn_id=''
 );

-- name: WorkflowChatInputAccepted :one
-- Inspect the original target even if restore has changed its current run.
-- A keyed message or a provider binding alone does not prove acceptance.
SELECT EXISTS(
 SELECT 1 FROM workflow_owners o
 JOIN coordination_work_requests w ON w.id=o.request_id AND w.target_session_id=o.root
 JOIN conversation_messages m ON m.client_message_id=sqlc.arg(delivery_id)
  AND m.client_message_id<>'' AND m.role='user' AND m.sender_session_id=w.caller_session_id
 JOIN conversation_turns t ON t.id=m.turn_id AND t.conversation_id=m.conversation_id
  AND t.handled_by_session_id=o.root AND t.handled_by_review_id IS NULL
 JOIN conversation_input_receipts r ON r.turn_id=t.id AND r.provider_turn_id=t.provider_turn_id
 WHERE o.root=sqlc.arg(root) AND o.executor='engine' AND w.id=sqlc.arg(request_id)
  AND w.operation='spawn' AND w.target_mode='chat' AND w.phase='finished' AND w.outcome='interrupted'
);

-- name: WorkflowCatalogue :many
SELECT c.*, f.generation, f.name, f.description, f.archived
FROM workflow_catalogue c JOIN workflow_families f
 ON f.project_id=c.project_id AND f.family=substr(c.ref,1,instr(c.ref,'@')-1)
WHERE c.project_id=? ORDER BY c.ref;

-- name: WorkflowFamily :one
SELECT * FROM workflow_families WHERE project_id=? AND family=?;

-- name: TouchWorkflowFamily :one
INSERT INTO workflow_families(project_id,family,name,description) VALUES(sqlc.arg(project_id),sqlc.arg(family),sqlc.arg(name),sqlc.arg(description))
ON CONFLICT(project_id,family) DO UPDATE SET generation=generation+1,
 name=CASE WHEN excluded.name='' THEN name ELSE excluded.name END,
 description=CASE WHEN excluded.name='' THEN description ELSE excluded.description END
WHERE NOT deleted AND (excluded.name='' OR NOT EXISTS (
 SELECT 1 FROM workflow_catalogue c WHERE c.project_id=excluded.project_id AND substr(c.ref,1,instr(c.ref,'@')-1)=excluded.family
))
RETURNING *;

-- name: CreateWorkflowDefinition :execrows
INSERT INTO workflow_catalogue(project_id,ref,revision,published,source)
VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING;

-- name: SaveWorkflowDefinition :execrows
UPDATE workflow_catalogue SET revision=revision+1,published=?,source=?
WHERE project_id=? AND ref=? AND revision=? AND NOT published;

-- name: ReservedWorkflowVersions :many
SELECT ref FROM removed_workflow_versions WHERE project_id=? ORDER BY ref;

-- name: RetiredWorkflowFamilies :many
SELECT family FROM workflow_families WHERE project_id=? AND deleted;

-- name: UpdateWorkflowFamily :execrows
UPDATE workflow_families SET name=?,description=?,archived=?,deleted=?,draft_floor=?,generation=generation+1
WHERE project_id=? AND family=? AND generation=? AND NOT deleted;

-- name: DeleteWorkflowDraft :execrows
DELETE FROM workflow_catalogue WHERE project_id=? AND ref=? AND revision=? AND NOT published;

-- name: DeleteWorkflowPublications :execrows
DELETE FROM workflow_catalogue WHERE project_id=? AND substr(ref,1,instr(ref,'@')-1)=sqlc.arg(family) AND published;

-- name: WorkflowSelections :many
SELECT CAST(kind AS TEXT) AS kind, id, CAST(COALESCE(ref,'') AS TEXT) AS ref,
 CAST(COALESCE(snapshot,'') AS TEXT) AS snapshot, CAST(invalid AS INTEGER) AS invalid,
 CAST(COALESCE(snapshot IN (SELECT digest FROM removed_workflow_graphs),0) AS INTEGER) AS obsolete
FROM workflow_selections WHERE project_id=sqlc.arg(project_id) AND (invalid OR COALESCE(ref,'')<>'' OR COALESCE(snapshot,'')<>'') ORDER BY kind,id;

-- name: PinWorkflowOutput :exec
INSERT INTO workflow_pins(run_id,ref,artifact,session,path,version,sha,content)
VALUES(?,?,?,?,?,?,?,?);

-- name: WorkflowTimeline :many
SELECT * FROM workflow_commands WHERE run_id=? ORDER BY revision,rowid;

-- name: ResetPlanningOwner :exec
UPDATE workflow_owners SET executor='legacy',obsolete_agents=0,workflow_ref='',snapshot='',item='',request_id='',brief='',provisioned=0,assign=0,problem=''
WHERE root=? AND run_id='' AND item='';

-- name: PriorWorkflowRun :one
SELECT id FROM workflow_runs WHERE root=? AND snapshot=? ORDER BY epoch DESC,cycle DESC LIMIT 1;

-- name: InheritWorkflowPins :exec
INSERT INTO workflow_pins(run_id,ref,artifact,session,path,version,sha,content)
SELECT sqlc.arg(next_run),ref,artifact,session,path,version,sha,content FROM workflow_pins AS old
WHERE old.run_id=sqlc.arg(previous_run) AND old.ref NOT LIKE 'input/%';

-- name: GetWorkflowRecheck :one
SELECT * FROM workflow_rechecks WHERE run_id=? AND request_id=?;

-- name: RecordWorkflowRecheck :exec
INSERT INTO workflow_rechecks(run_id,request_id,effect_key,evidence,actor,requested_at)
VALUES(?,?,?,?,?,?);

-- name: BindWorkflowAgent :execrows
-- The claimed resource excludes other senders through settlement. Pin
-- the previous owner here, never from a caller-provided child or request.
UPDATE workflow_commands SET agent_request=sqlc.arg(agent_request),review_pass=sqlc.arg(review_pass),agent_generation=generation,
 agent_previous=coalesce((
    SELECT c.agent_request FROM workflow_commands c
    WHERE workflow_commands.resource<>'' AND c.resource=workflow_commands.resource
     AND c.run_id=workflow_commands.run_id AND c.effect_key<>workflow_commands.effect_key
     AND c.agent_request<>'' AND c.agent_generation>0 AND c.status<>'retired'
    ORDER BY c.revision DESC,c.rowid DESC LIMIT 1
 ),'')
 WHERE workflow_commands.effect_key=sqlc.arg(effect_key) AND workflow_commands.generation=sqlc.arg(generation) AND workflow_commands.status='claimed' AND workflow_commands.superseded=0 AND workflow_commands.agent_request='';

-- name: ReleaseUndeliveredAgent :execrows
-- Keep the request and failure receipt for inspection. Release both sides
-- of the binding even if the next head arrives after this settlement.
UPDATE workflow_commands SET agent_generation=0,agent_previous='',
 status=CASE WHEN superseded THEN 'retired' ELSE status END
 WHERE effect_key=sqlc.arg(effect_key) AND generation=sqlc.arg(generation)
 AND status='settled' AND result_turn='' AND resource<>''
 AND EXISTS (
    SELECT 1 FROM coordination_work_requests w
    WHERE w.id=workflow_commands.agent_request AND w.wake_suppressed AND w.blocked_reason=''
      AND w.phase='finished' AND (
        (w.outcome='cancelled' AND w.target_turn_id='' AND w.accepted_at IS NULL AND (w.operation='send' OR w.target_session_id=''))
        -- Lock interrupts queued Chat turns. Require the exact same outcome
        -- on the linked turn and proof that dispatch never started.
        OR (w.operation='send' AND w.target_mode='chat' AND w.outcome IN ('cancelled','interrupted') AND EXISTS (
            SELECT 1 FROM conversation_turns t
            JOIN conversation_messages m ON m.turn_id=t.id AND m.conversation_id=t.conversation_id
            JOIN coordination_work_requests prev ON prev.id=workflow_commands.agent_previous
            WHERE t.id=w.target_turn_id AND t.handled_by_session_id=w.target_session_id
              AND prev.target_session_id=w.target_session_id AND prev.caller_session_id=w.caller_session_id
              AND m.client_message_id=sqlc.arg(client_message_id) AND m.sender_session_id=w.caller_session_id
              AND m.role='user' AND m.origin='automation' AND NOT m.authored_by_user
              AND t.state=w.outcome AND t.started_at IS NULL AND t.promotion_started_at IS NULL
              AND t.promoted_to_turn_id IS NULL AND NOT t.batched_input
              AND t.provider_input_text='' AND t.provider_turn_id=''
        ))
      )
 );

-- name: WorkflowAgentCommand :one
SELECT * FROM workflow_commands WHERE agent_request=? AND agent_request<>'';

-- name: SubmitWorkflowResult :execrows
UPDATE workflow_commands SET result_turn=?,result_json=?
 WHERE effect_key=? AND generation=? AND agent_generation=generation AND agent_request=?
 AND status='claimed' AND superseded=0 AND result_turn='';

-- name: SuppressWorkflowWake :exec
UPDATE coordination_work_requests SET wake_suppressed=1,wake_state='unavailable',wake_error='Managed by workflow'
 WHERE id=? AND phase='pending';

-- name: ObsoleteWorkflowSessions :many
SELECT id FROM sessions WHERE COALESCE(task_parent_id,id) IN (SELECT root FROM obsolete_workflow_roots)
 ORDER BY task_parent_id IS NULL,id;

-- name: ObsoleteWorkflowGroups :many
SELECT s.id AS task_id,g.id AS group_id
FROM obsolete_workflow_roots o JOIN sessions s ON s.id=o.root
JOIN task_group_memberships m ON m.task_id=s.id
JOIN task_groups g ON g.id=m.group_id AND g.project_id=s.project_id
WHERE NOT g.retired AND s.kind='worker' AND s.task_parent_id IS NULL;

-- name: ClearObsoleteStops :exec
DELETE FROM task_group_stops WHERE task_id IN (SELECT root FROM obsolete_workflow_roots);

-- name: ClearObsoleteSessions :exec
DELETE FROM sessions WHERE COALESCE(task_parent_id,id) IN (SELECT root FROM obsolete_workflow_roots);

-- name: ClearObsoleteRoots :exec
DELETE FROM obsolete_workflow_roots;

-- name: ClearOldWorkflowSnapshots :exec
DELETE FROM workflow_snapshots WHERE digest IN (SELECT digest FROM obsolete_workflow_graphs)
 AND NOT EXISTS (SELECT 1 FROM workflow_runs WHERE snapshot=workflow_snapshots.digest)
 AND NOT EXISTS (SELECT 1 FROM workflow_owners WHERE snapshot=workflow_snapshots.digest);

-- name: ClearObsoleteGraphs :exec
DELETE FROM obsolete_workflow_graphs;

-- name: ResolveUnreservedAgent :execrows
UPDATE workflow_commands SET status=sqlc.arg(next_status),expires=0,agent_request='',agent_generation=0,review_pass='',agent_previous=''
 WHERE effect_key=sqlc.arg(effect_key) AND generation=sqlc.arg(generation) AND status='claimed' AND result_turn=''
 AND NOT EXISTS (SELECT 1 FROM coordination_work_requests WHERE id=workflow_commands.agent_request);

-- Inspection keeps unresolved exchanges outside the history window.
-- name: WorkflowInspectionCommands :many
SELECT * FROM workflow_commands WHERE workflow_commands.run_id=sqlc.arg(run)
AND (status NOT IN ('settled','retired') OR effect_key IN (
 SELECT effect_key FROM workflow_commands WHERE run_id=sqlc.arg(run) AND status IN ('retired','settled')
 ORDER BY revision DESC,rowid DESC LIMIT sqlc.arg(window_size)
)) ORDER BY revision,rowid;

-- name: WorkflowInspectionDecisions :many
SELECT * FROM workflow_commands WHERE run_id=? AND decision_id IS NOT NULL AND revision<=?
ORDER BY revision,rowid;

-- name: WorkflowPageCommands :many
SELECT * FROM workflow_commands WHERE run_id=sqlc.arg(run)
AND revision>=sqlc.arg(first_revision) AND revision<sqlc.arg(before_revision)
ORDER BY revision,rowid;

-- name: WorkflowInspectionHistory :many
SELECT revision,recorded,transitions,evidence FROM workflow_history
WHERE run_id=sqlc.arg(run_id) AND revision < sqlc.arg(before_revision)
ORDER BY revision DESC LIMIT sqlc.arg(window_size);

-- name: WorkflowInspectionSignals :many
SELECT * FROM workflow_signals WHERE workflow_signals.run_id=sqlc.arg(run)
AND (offered OR receipt<>'' OR signal_key IN (
 SELECT signal_key FROM workflow_signals WHERE run_id=sqlc.arg(run) AND NOT offered AND receipt=''
 ORDER BY revision DESC,rowid DESC LIMIT sqlc.arg(window_size)
)) ORDER BY revision,rowid;

-- name: WorkflowInspectionAgents :many
SELECT w.id,w.phase,w.target_session_id,w.target_turn_id,w.outcome,w.operation,
 CAST(coalesce(t.state,'') AS TEXT) AS turn_state
FROM coordination_work_requests w JOIN sessions s ON s.id=w.target_session_id
LEFT JOIN conversation_turns t ON t.id=w.target_turn_id AND t.handled_by_session_id=s.id
WHERE s.task_parent_id=sqlc.arg(root) AND w.caller_session_id=sqlc.arg(root)
AND w.id IN (SELECT value FROM json_each(sqlc.arg(requests)));

-- name: WorkflowInspectionReviews :many
SELECT id,review_id,batch_id,parent_run_id,pr_url,target_sha,workflow_base_sha,
       harness,status,verdict,created_at,github_review_id,delivered_at,body,
       CAST(CASE WHEN json_valid(panel_snapshot)
            THEN (SELECT count(*) FROM json_each(panel_snapshot,'$.MemberSettings'))
            ELSE 0 END AS INTEGER) AS expected_reports,
       CAST(coalesce((
           SELECT member.value FROM review_run AS parent,
                  json_each(CASE WHEN json_valid(parent.panel_snapshot) THEN parent.panel_snapshot END,
                            '$.MemberSettings') AS member
           WHERE parent.id=review_run.parent_run_id AND parent.session_id=review_run.session_id
             AND member.key=review_run.review_id AND member.type='text'
       ), '') AS TEXT) AS setting_id
FROM review_run WHERE review_run.session_id=sqlc.arg(root) AND (
 id IN (SELECT value FROM json_each(sqlc.arg(passes)))
 OR batch_id IN (SELECT value FROM json_each(sqlc.arg(batches)))
 OR parent_run_id IN (SELECT id FROM review_run WHERE session_id=sqlc.arg(root)
 AND batch_id IN (SELECT value FROM json_each(sqlc.arg(batches)))))
ORDER BY created_at DESC,id LIMIT sqlc.arg(window_size);

-- name: WorkflowInspectionChecks :many
SELECT c.pr_url,c.name,c.commit_hash,c.status,c.url,c.created_at
FROM pr_checks c JOIN pr p ON p.url=c.pr_url AND p.head_sha=c.commit_hash
WHERE p.session_id=? AND c.commit_hash<>''
ORDER BY c.pr_url,c.name LIMIT ?;

-- name: WorkflowRunPage :many
-- Order by insertion, including runs without a first journal timestamp.
SELECT CAST(r.rowid AS INTEGER) AS cursor_id, r.id, r.root, r.snapshot, r.active, r.blocked,
 s.display_name, o.run_id AS current_id,
 CAST(COALESCE((SELECT recorded FROM workflow_history h WHERE h.run_id=r.id ORDER BY revision LIMIT 1),0) AS INTEGER) AS started
FROM workflow_runs r
JOIN sessions s ON s.id=r.root
JOIN workflow_owners o ON o.root=r.root
JOIN workflow_snapshots g ON g.digest=r.snapshot
WHERE s.project_id=sqlc.arg(project_id) AND r.executor='engine'
 AND (sqlc.arg(before_id)=0 OR r.rowid<sqlc.arg(before_id))
 AND instr(g.graph,sqlc.arg(source_key))>0
ORDER BY r.rowid DESC LIMIT 21;

-- name: WorkflowSavedPage :many
SELECT CAST(u.kind AS TEXT) AS kind,u.id,CAST(COALESCE(u.ref,'') AS TEXT) AS ref,
 CAST(COALESCE(u.snapshot,'') AS TEXT) AS snapshot,
 CAST(COALESCE(i.title,s.display_name,'') AS TEXT) AS title,
 CAST(CASE WHEN i.draft THEN 'Draft' ELSE COALESCE(i.state,'') END AS TEXT) AS status,
 CAST(COALESCE(o.run_id,'') AS TEXT) AS run_id
FROM workflow_selections u
LEFT JOIN work_queue_items i ON u.kind='Queue item' AND i.id=u.id AND i.project_id=u.project_id
LEFT JOIN sessions s ON u.kind='Task' AND s.id=u.id AND s.project_id=u.project_id
LEFT JOIN workflow_owners o ON o.root=s.id
LEFT JOIN workflow_snapshots g ON g.digest=u.snapshot
WHERE u.project_id=sqlc.arg(project_id) AND u.kind IN ('Queue item','Task','Project defaults')
 AND (u.kind,u.id)>(sqlc.arg(after_kind),sqlc.arg(after_id))
 AND (u.ref=sqlc.arg(ref) OR instr(g.graph,sqlc.arg(source_key))>0
      OR (u.kind='Project defaults' AND COALESCE(u.ref,'')<>'' AND COALESCE(u.snapshot,'')=''))
ORDER BY u.kind,u.id LIMIT 21;

-- name: PendingImplementationRoots :many
SELECT s.id FROM sessions s
 JOIN workflow_owners o ON o.root=s.id AND o.executor='legacy'
 JOIN task_workflows t ON t.task_id=s.id AND t.lifecycle IN ('open','on_hold')
 WHERE s.kind='worker' AND s.task_parent_id IS NULL AND s.is_terminated=0
 AND s.is_task_preparation=0 AND s.task_type IN ('','implementation') ORDER BY s.id;

-- name: ImplementationRoots :many
SELECT id FROM sessions WHERE kind='worker' AND task_parent_id IS NULL AND is_task_preparation=0
 AND task_type IN ('','implementation') ORDER BY id;

-- name: ImplementationUnboundItems :many
SELECT id FROM work_queue_items WHERE lead_session_id='' AND state IN ('pending','in_progress')
 AND COALESCE(json_extract(settings_json,'$.taskType'),'') IN ('','implementation')
 ORDER BY id;

-- name: RequireImplementationApproval :execrows
UPDATE work_queue_items SET error=sqlc.arg(reason),revision=revision+1,updated_at=sqlc.arg(now)
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND state='pending' AND draft=0
 AND lead_session_id='' AND started_at IS NULL AND error=''
 AND COALESCE(json_extract(settings_json,'$.workflowRef'),'')='';

-- name: ImplementationShutdownPause :one
-- Only the current running intent can own a shutdown capture. An explicit
-- stop or a later restart of the queue changes the generation. A lane
-- pause only prevents admission of new cycles.
SELECT p.snapshot_json FROM work_queue_pauses p
 JOIN work_queue_items i ON i.id=p.item_id
 JOIN project_work_queues q ON q.project_id=i.project_id AND q.generation=p.generation
 WHERE p.item_id=sqlc.arg(item) AND q.running=1 AND q.error='' AND p.generation>0
 AND i.phase='paused' AND i.error='' AND i.runtime_failures=0
 AND EXISTS(SELECT 1 FROM work_queue_lanes l WHERE l.id=i.lane_id AND l.project_id=i.project_id AND l.completed=0)
 AND json_extract(p.snapshot_json,'$.generation')=p.generation;

-- name: AdoptImplementationItem :execrows
UPDATE work_queue_items SET settings_json=json_set(settings_json,
 '$.workflowRef',CAST(sqlc.arg(ref) AS TEXT),'$.workflowSnapshot',CAST(sqlc.arg(snapshot) AS TEXT)),
 phase=CASE WHEN phase='paused' THEN 'running' ELSE phase END,
 revision=revision+1, updated_at=sqlc.arg(now)
WHERE id=sqlc.arg(id) AND revision=sqlc.arg(revision) AND lead_session_id=sqlc.arg(root)
 AND pr_cycle=sqlc.arg(cycle) AND cancel_requested=0 AND obsolete_agents=0
 AND ((state='in_progress' AND (phase='running' OR (phase='paused' AND CAST(sqlc.arg(shutdown_generation) AS INTEGER)>0)))
   OR (state='completed' AND outcome='completed'))
 AND COALESCE(json_extract(settings_json,'$.workflowRef'),'')=''
 AND COALESCE(json_extract(settings_json,'$.workflowSnapshot'),'')='';

-- name: ImplementationOutstanding :one
SELECT EXISTS(
 SELECT 1 FROM workflow_chat_openings WHERE workflow_chat_openings.root=sqlc.arg(root) AND withdrawn=0
 -- An epoch change retires pending work, but claimed commands may still
 -- need reconciliation even after the previous run becomes inactive.
 UNION ALL SELECT 1 FROM workflow_runs r WHERE r.root=sqlc.arg(root)
 AND (r.active=1 OR r.blocked=1 OR EXISTS (SELECT 1 FROM workflow_commands c
     WHERE c.run_id=r.id AND c.status NOT IN ('settled','retired')))
 UNION ALL SELECT 1 FROM work_queue_followup_owners WHERE work_queue_followup_owners.item_id=sqlc.arg(item)
 UNION ALL SELECT 1 FROM work_queue_unretired_failed_inputs WHERE work_queue_unretired_failed_inputs.item_id=sqlc.arg(item)
 UNION ALL SELECT 1 FROM work_queue_pauses WHERE work_queue_pauses.item_id=sqlc.arg(item)
 AND (CAST(sqlc.arg(shutdown_generation) AS INTEGER)=0 OR generation<>sqlc.arg(shutdown_generation))
);

-- name: WorkflowProviderAttempts :many
SELECT c.* FROM workflow_commands c JOIN workflow_runs r ON c.run_id=r.id
WHERE r.executor='engine' AND r.root=sqlc.arg(root)
 AND c.resource='provider/'||r.root AND c.generation>0 ORDER BY c.rowid;

-- name: AdoptedManualRelease :one
-- A pre-engine release has no signal to consume. Only the exact saved
-- manual lane may start a monitor without a delivery contract.
SELECT EXISTS(SELECT 1 FROM work_queue_items i JOIN workflow_owners o ON o.item=i.id AND o.root=i.lead_session_id
 WHERE o.root=sqlc.arg(root) AND o.executor='engine' AND o.snapshot=sqlc.arg(snapshot)
 AND o.request_id='queue-lead-'||i.id AND json_extract(i.settings_json,'$.workflowRef')=o.workflow_ref
 AND i.id=sqlc.arg(item) AND i.pr_cycle=sqlc.arg(cycle) AND i.revision=sqlc.arg(revision)
 AND i.state='completed' AND i.outcome='completed' AND i.cancel_requested=0
 AND json_extract(i.settings_json,'$.workflowSnapshot')=o.snapshot
 AND COALESCE(json_extract(i.settings_json,'$.autoMerge'),0)=0
 AND NOT EXISTS(SELECT 1 FROM workflow_runs p WHERE p.item=i.id AND p.cycle=i.pr_cycle AND p.contract<>''));
