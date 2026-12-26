-- +goose Up
CREATE INDEX inbox_interactions ON conversation_activities(conversation_id,request_id)
 WHERE status='pending' AND kind IN ('user_input','approval');
CREATE INDEX inbox_sessions ON sessions(activity_state)
 WHERE activity_state IN ('waiting_input','blocked') OR provision_state='failed';
CREATE INDEX inbox_delivery ON planning_results(task_id,epoch,delivered_at DESC,id DESC) WHERE presentation_only=0;
CREATE INDEX inbox_queue ON work_queue_items(project_id,id) WHERE error<>'' OR phase='blocked';
CREATE INDEX inbox_activity ON sessions(project_id,updated_at DESC,id);
CREATE INDEX inbox_notifications ON notifications(project_id,created_at DESC,id) WHERE dismissed_at IS NULL;
CREATE INDEX inbox_checks ON pr(updated_at DESC,url);
CREATE INDEX inbox_recovery ON task_operations(task_id) WHERE phase='recovery_required';

CREATE INDEX inbox_automation ON conversation_messages(created_at DESC,id)
 WHERE origin='automation' AND authored_by_user=0;
CREATE INDEX inbox_reviews ON pr(session_id) WHERE pr_state='open' AND review_decision='changes_requested';
CREATE INDEX inbox_limits ON task_cost_limits(task_id) WHERE reached=1;
CREATE INDEX inbox_waiting_merge ON notifications(session_id,pr_url) WHERE type='ready_to_merge' AND resolved_at IS NULL;

-- +goose Down
DROP INDEX inbox_waiting_merge;
DROP INDEX inbox_limits;
DROP INDEX inbox_reviews;
DROP INDEX inbox_automation;
DROP INDEX inbox_recovery;
DROP INDEX inbox_checks;
DROP INDEX inbox_notifications;
DROP INDEX inbox_activity;
DROP INDEX inbox_queue;
DROP INDEX inbox_delivery;
DROP INDEX inbox_sessions;
DROP INDEX inbox_interactions;
