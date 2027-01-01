-- +goose Up
-- Only subscribers present at the first committed page are covered by the
-- sweep's frozen upper bound. A new subscription must see a full sweep.
ALTER TABLE automation_subscriptions ADD COLUMN baseline_started BOOLEAN NOT NULL DEFAULT FALSE;
-- +goose StatementBegin
CREATE TRIGGER automation_reset_baseline AFTER UPDATE OF stream ON automation_subscriptions
WHEN NEW.stream<>OLD.stream BEGIN
    UPDATE automation_subscriptions SET baseline_started=FALSE WHERE automation_id=NEW.automation_id;
END;
-- +goose StatementEnd

-- Probes and scheduled reads share a provider's deadline, even when the
-- resource that incurred the limit has no subscription or is later removed.
CREATE TABLE provider_cooldowns (
    host TEXT PRIMARY KEY,
    until_ms INTEGER NOT NULL
);

-- +goose Down
DROP TABLE provider_cooldowns;
DROP TRIGGER automation_reset_baseline;
ALTER TABLE automation_subscriptions DROP COLUMN baseline_started;
