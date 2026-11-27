-- +goose Up
ALTER TABLE work_queue_items ADD COLUMN pr_cycle INTEGER NOT NULL DEFAULT 0 CHECK(pr_cycle >= 0);

-- Before this feature, only an unfinished delivery could capture controllers.
-- Do not adopt its leftover snapshots as newly delivered follow-up ownership.
DELETE FROM work_queue_pauses WHERE item_id IN (SELECT id FROM work_queue_items WHERE state='completed');

-- Ownership before PR admission must not reserve a lane or erase prior delivery.
-- Requests, visible current-branch turns and retained pause snapshots are durable
-- facts; this view does not store a derived session/display status.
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

-- +goose StatementBegin
CREATE TRIGGER work_queue_pause_insert AFTER INSERT ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=NEW.item_id;
END;
CREATE TRIGGER work_queue_pause_update AFTER UPDATE ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=NEW.item_id;
END;
CREATE TRIGGER work_queue_pause_delete AFTER DELETE ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=OLD.item_id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER work_queue_pause_delete;
DROP TRIGGER work_queue_pause_update;
DROP TRIGGER work_queue_pause_insert;
DROP VIEW work_queue_followup_owners;
DROP VIEW work_queue_followup_live_owners;
ALTER TABLE work_queue_items DROP COLUMN pr_cycle;
