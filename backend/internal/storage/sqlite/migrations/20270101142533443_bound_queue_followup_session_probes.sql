-- +goose Up
-- The unfinished-request check already has the rowids for this task family.
-- A covering index such as inbox_activity can otherwise make SQLite visit
-- every session in the project for each completed item. NOT INDEXED keeps
-- the integer primary key available while excluding those secondary indexes.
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
  OR EXISTS(SELECT 1 FROM sessions s NOT INDEXED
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
