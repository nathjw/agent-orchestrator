-- +goose Up
-- An existing owner may finish. If its reservation rolls back instead, the
-- claim must remember the hold even across restore and daemon restart.
ALTER TABLE automation_runs ADD COLUMN hold_on_release BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE automation_runs SET hold_on_release=TRUE
WHERE status='spawning' AND NOT stop_requested AND EXISTS (
    SELECT 1 FROM automations a WHERE a.id=automation_runs.automation_id
      AND (a.archived_at IS NOT NULL OR (source='scheduled' AND NOT a.enabled))
);
UPDATE automation_runs SET held=TRUE
WHERE status='pending' AND automation_id IN (SELECT id FROM automations WHERE archived_at IS NOT NULL);

-- +goose StatementBegin
CREATE TRIGGER automation_hold_reservation AFTER UPDATE OF enabled, archived_at ON automations
WHEN (OLD.enabled AND NOT NEW.enabled) OR NEW.archived_at IS NOT NULL BEGIN
    UPDATE automation_runs SET hold_on_release=TRUE
    WHERE automation_id=NEW.id AND status='spawning' AND NOT stop_requested
      AND (source='scheduled' OR NEW.archived_at IS NOT NULL)
      AND EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);
END;
-- +goose StatementEnd

-- +goose Down
ALTER TABLE automation_runs ADD COLUMN downgrade_guard INTEGER CHECK (status<>'spawning' OR NOT hold_on_release);
ALTER TABLE automation_runs DROP COLUMN downgrade_guard;
DROP TRIGGER automation_hold_reservation;
ALTER TABLE automation_runs DROP COLUMN hold_on_release;
