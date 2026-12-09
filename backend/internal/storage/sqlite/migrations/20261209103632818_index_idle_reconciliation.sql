-- +goose Up

-- The queue repeatedly checks for unretired failures. Keep unrelated historical
-- payloads out of that scan, and cover every request column used by the view.
CREATE INDEX coordination_work_queue_failures
ON coordination_work_requests(id, caller_session_id, target_session_id, phase, outcome, wake_state, wake_error)
WHERE phase = 'finished' AND outcome IN ('failed','delivery_unknown')
  AND wake_state = 'unavailable' AND wake_error IN ('','Managed by project work queue');

-- Follow-up ownership needs either endpoint of unfinished work, including
-- pending requests that are deliberately absent from coordination_work_native.
CREATE INDEX coordination_work_unfinished_caller
ON coordination_work_requests(caller_session_id) WHERE phase <> 'finished';
CREATE INDEX coordination_work_unfinished_target
ON coordination_work_requests(target_session_id) WHERE phase <> 'finished';

-- Delivery IDs are looked up across conversations (a conversation can move
-- between sessions). The existing conversation-first index cannot serve this.
CREATE INDEX conversation_messages_coordination_delivery
ON conversation_messages(client_message_id, turn_id)
WHERE role = 'user' AND client_message_id <> '';

-- Preserve ownership predicates while probing each unfinished request endpoint
-- directly. A join across both endpoints otherwise scans pending request history.
-- Resolve the task family by primary/parent keys, not a project-wide session
-- scan for every completed task. Row IDs are covered by the existing indexes
-- and let the outer project index seek (project_id, rowid) directly. They are
-- used only within this statement; no row ID is persisted. Predicates stay intact.
DROP VIEW work_queue_followup_live_owners;
CREATE VIEW work_queue_followup_live_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.lead_session_id<>'' AND EXISTS(
 SELECT 1 FROM sessions s WHERE s.project_id=i.project_id AND s.is_terminated=FALSE
  AND s.rowid IN (SELECT lead.rowid FROM sessions lead WHERE lead.id=i.lead_session_id UNION ALL
     SELECT child.rowid FROM sessions child WHERE child.task_parent_id=i.lead_session_id)
  AND (s.activity_state<>'exited' OR (s.session_mode='chat' AND s.hibernated_at IS NOT NULL)
   OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
    WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
     AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running')))
);

DROP VIEW work_queue_followup_owners;
CREATE VIEW work_queue_followup_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.state='completed' AND i.outcome='completed' AND i.lead_session_id<>''
 AND json_extract(i.settings_json,'$.autoMerge')=TRUE
 AND (NOT EXISTS(SELECT 1 FROM work_queue_pauses done WHERE done.item_id=i.id
   AND done.generation=(SELECT MAX(latest.generation) FROM work_queue_pauses latest WHERE latest.item_id=i.id)
   AND json_extract(done.snapshot_json,'$.cancelled')=TRUE)
  OR EXISTS(SELECT 1 FROM work_queue_followup_live_owners live WHERE live.item_id=i.id))
 AND (
  EXISTS(SELECT 1 FROM work_queue_pauses p WHERE p.item_id=i.id)
  OR i.error LIKE 'Manual intervention required:%'
  OR EXISTS(SELECT 1 FROM work_queue_unretired_failed_inputs f WHERE f.item_id=i.id)
  OR EXISTS(SELECT 1 FROM sessions s
     WHERE s.project_id=i.project_id
       AND s.rowid IN (SELECT lead.rowid FROM sessions lead WHERE lead.id=i.lead_session_id UNION ALL
     SELECT child.rowid FROM sessions child WHERE child.task_parent_id=i.lead_session_id)
       AND (EXISTS(SELECT 1 FROM coordination_work_requests w
                   WHERE w.caller_session_id=s.id AND w.phase<>'finished')
         OR EXISTS(SELECT 1 FROM coordination_work_requests w
                   WHERE w.target_session_id=s.id AND w.phase<>'finished')))
  OR EXISTS(SELECT 1 FROM sessions s WHERE s.project_id=i.project_id
     AND s.rowid IN (SELECT lead.rowid FROM sessions lead WHERE lead.id=i.lead_session_id UNION ALL
     SELECT child.rowid FROM sessions child WHERE child.task_parent_id=i.lead_session_id)
     AND s.is_terminated=FALSE AND s.task_agent_locked=FALSE AND s.task_agent_archived=FALSE
     AND (s.activity_state IN ('active','blocked','waiting_input') OR s.conversation_checkpoint_unsettled=TRUE
       OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
          WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
            AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running'))))
  OR (i.cancel_requested=FALSE AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=i.lead_session_id AND pr.pr_state IN ('open','draft')))
 );

-- +goose Down
DROP VIEW work_queue_followup_live_owners;
CREATE VIEW work_queue_followup_live_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.lead_session_id<>'' AND EXISTS(
 SELECT 1 FROM sessions s WHERE s.project_id=i.project_id AND s.is_terminated=FALSE
  AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id)
  AND (s.activity_state<>'exited' OR (s.session_mode='chat' AND s.hibernated_at IS NOT NULL)
   OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
    WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
     AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running')))
);

DROP VIEW work_queue_followup_owners;
CREATE VIEW work_queue_followup_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.state='completed' AND i.outcome='completed' AND i.lead_session_id<>''
 AND json_extract(i.settings_json,'$.autoMerge')=TRUE
 AND (NOT EXISTS(SELECT 1 FROM work_queue_pauses done WHERE done.item_id=i.id
   AND done.generation=(SELECT MAX(latest.generation) FROM work_queue_pauses latest WHERE latest.item_id=i.id)
   AND json_extract(done.snapshot_json,'$.cancelled')=TRUE)
  OR i.id IN (SELECT item_id FROM work_queue_followup_live_owners))
 AND (
  EXISTS(SELECT 1 FROM work_queue_pauses p WHERE p.item_id=i.id)
  OR i.error LIKE 'Manual intervention required:%'
  OR EXISTS(SELECT 1 FROM work_queue_unretired_failed_inputs f WHERE f.item_id=i.id)
  OR EXISTS(SELECT 1 FROM coordination_work_requests w JOIN sessions s
     ON s.id=w.caller_session_id OR s.id=w.target_session_id
     WHERE w.phase<>'finished' AND s.project_id=i.project_id
       AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id))
  OR EXISTS(SELECT 1 FROM sessions s WHERE s.project_id=i.project_id
     AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id)
     AND s.is_terminated=FALSE AND s.task_agent_locked=FALSE AND s.task_agent_archived=FALSE
     AND (s.activity_state IN ('active','blocked','waiting_input') OR s.conversation_checkpoint_unsettled=TRUE
       OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
          WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
            AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running'))))
  OR (i.cancel_requested=FALSE AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=i.lead_session_id AND pr.pr_state IN ('open','draft')))
 );

DROP INDEX conversation_messages_coordination_delivery;
DROP INDEX coordination_work_unfinished_target;
DROP INDEX coordination_work_unfinished_caller;
DROP INDEX coordination_work_queue_failures;
