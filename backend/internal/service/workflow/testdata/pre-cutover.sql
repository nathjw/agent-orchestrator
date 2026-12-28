-- Ordinary persisted rows on 4881dd9156, before Implementation defaulted.
INSERT INTO projects(id,path,registered_at) VALUES ('project','/fixture',CURRENT_TIMESTAMP);
INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,model,effort,
                     reviewer_harness,activity_last_at,created_at,updated_at)
SELECT name,'project',n,kind,'codex','chat','/fixture/'||name,'saved','high','claude-code',
       '2026-01-01 00:00:00','2025-01-01 00:00:00',CURRENT_TIMESTAMP
FROM (SELECT 'idle' name,1 n,'worker' kind UNION ALL SELECT 'held',2,'worker'
      UNION ALL SELECT 'history',3,'worker' UNION ALL SELECT 'uncertain',4,'worker'
      UNION ALL SELECT 'active',5,'worker' UNION ALL SELECT 'released',6,'worker'
      UNION ALL SELECT 'supervisor',7,'orchestrator');
UPDATE sessions SET activity_state='exited' WHERE id IN ('held','history');
UPDATE sessions SET is_terminated=1 WHERE id='history';
UPDATE task_workflows SET lifecycle='on_hold' WHERE task_id='held';
UPDATE task_workflows SET lifecycle='archived',previous_lifecycle='completed',completion_reason='accepted',
                          completed_at=CURRENT_TIMESTAMP WHERE task_id='history';
INSERT INTO task_auto_merge(task_id,enabled,state) VALUES ('uncertain',1,'pending');
INSERT INTO pr(url,session_id,number,head_sha,updated_at)
VALUES ('https://github.com/example/project/pull/1','uncertain',1,'head-A',CURRENT_TIMESTAMP);

INSERT INTO project_work_queues(project_id,running,generation,created_at,updated_at)
VALUES ('project',1,3,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
INSERT INTO work_queue_lanes(id,project_id,name,position,created_at)
VALUES ('lane','project','First',1,CURRENT_TIMESTAMP);
INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at)
SELECT name,'project','lane',n,'original brief',
       '{"lead":{"agent":"codex","agentConfig":{"model":"saved","permissions":"auto"}},"mode":"chat","taskAgents":[],"autoReview":false}',
       'saved-'||name,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP
FROM (SELECT 'approved' name,3 n UNION ALL SELECT 'active',2 UNION ALL SELECT 'released',1);
UPDATE work_queue_items SET state='in_progress',phase='running',lead_session_id=id,orchestrator_id='supervisor',
    attempt='original-'||id,dispatch_id='dispatch-'||id,dispatch_accepted=1,started_at=CURRENT_TIMESTAMP
WHERE id='released';
UPDATE work_queue_items SET state='completed',phase='completed',outcome='completed',pr_cycle=2,
                            completed_at=CURRENT_TIMESTAMP WHERE id='released';
UPDATE work_queue_items SET state='in_progress',phase='running',lead_session_id=id,orchestrator_id='supervisor',
    attempt='original-'||id,dispatch_id='dispatch-'||id,dispatch_accepted=1,started_at=CURRENT_TIMESTAMP WHERE id='active';
UPDATE sessions SET client_request_id='work:queue-lead-'||id,client_request_hash='hash-'||id,
                    client_request_committed=1 WHERE id IN ('active','released');
INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,
    target_mode,target_turn_id,phase,outcome,wake_state,created_at,updated_at,accepted_at,completed_at,wake_accepted_at)
SELECT 'queue-lead-'||id,client_request_hash,'supervisor','spawn','{"spawn":{"prompt":"original brief"}}',
       id,'chat','turn-'||id,'finished','completed','accepted',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,
       CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM sessions WHERE id IN ('active','released');

INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,latest_sequence,created_at,updated_at)
SELECT 'chat-'||id,'session',project_id,id,id,1,created_at,updated_at FROM sessions WHERE id IN ('active','released','idle','history');
INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,provider_turn_id,state,requested_at,started_at,completed_at)
SELECT 'turn-'||session_id,id,session_id,'accepted-'||session_id,'completed',created_at,created_at,updated_at FROM conversations;
INSERT INTO conversation_messages(id,conversation_id,turn_id,sequence,role,origin,text,client_message_id,created_at,updated_at)
SELECT 'msg-'||s.id,c.id,'turn-'||s.id,1,'user',CASE WHEN s.client_request_id='' THEN 'human' ELSE 'automation' END,
       'original brief',s.client_request_id,s.created_at,s.updated_at FROM conversations c JOIN sessions s ON s.id=c.session_id;
