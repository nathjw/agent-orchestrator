-- +goose Up
ALTER TABLE automations ADD COLUMN archived_at TIMESTAMP CHECK (archived_at IS NULL OR NOT enabled);
DROP TRIGGER automation_pause;
DROP TRIGGER automation_owner_delete;
DROP TRIGGER automation_worktree_active;

-- Preserve both directions of ownership, including a session reserved before
-- session_id was adopted. Dropping the old table clears the reverse FK.
CREATE TABLE run_owners (session_id TEXT PRIMARY KEY, run_id TEXT NOT NULL);
INSERT INTO run_owners SELECT id, automation_run_id FROM sessions WHERE automation_run_id IS NOT NULL;
CREATE TABLE replacement_runs (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    scheduled_for TIMESTAMP NOT NULL,
    session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','spawning','running','completed','failed','cancelled','skipped')),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    claimed_at TIMESTAMP,
    lease_expires_at TIMESTAMP,
    started_at TIMESTAMP,
    finished_at TIMESTAMP,
    error_message TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    revision INTEGER CHECK (revision > 0),
    standalone BOOLEAN NOT NULL DEFAULT FALSE,
    held BOOLEAN NOT NULL DEFAULT FALSE,
    turn_result TEXT NOT NULL DEFAULT '',
    stage TEXT NOT NULL DEFAULT '',
    worktree_project_id TEXT NOT NULL DEFAULT '',
    repository_pins TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'scheduled',
    request_id TEXT UNIQUE,
    retry_of TEXT UNIQUE,
    retry_context TEXT NOT NULL DEFAULT '',
    released_from INTEGER,
    stop_requested BOOLEAN NOT NULL DEFAULT FALSE,
    CHECK ((source='scheduled' AND request_id IS NULL AND retry_of IS NULL)
        OR (source='manual' AND request_id IS NOT NULL AND retry_of IS NULL)
        OR (source='retry' AND request_id IS NOT NULL AND retry_of IS NOT NULL AND retry_context<>''))
);
INSERT INTO replacement_runs (id, automation_id, scheduled_for, session_id, status, attempt_count, claimed_at,
    lease_expires_at, started_at, finished_at, error_message, created_at, updated_at,
    revision, standalone, held, turn_result, stage, worktree_project_id, repository_pins)
SELECT id, automation_id, scheduled_for, session_id, status, attempt_count, claimed_at,
    lease_expires_at, started_at, finished_at, error_message, created_at, updated_at,
    revision, standalone, held, turn_result, stage, worktree_project_id, repository_pins FROM automation_runs ORDER BY rowid;
DROP TABLE automation_runs;
ALTER TABLE replacement_runs RENAME TO automation_runs;
UPDATE sessions SET automation_run_id=(SELECT run_id FROM run_owners WHERE session_id=sessions.id)
WHERE id IN (SELECT session_id FROM run_owners);
DROP TABLE run_owners;
CREATE INDEX idx_automation_runs_dispatch ON automation_runs(status, lease_expires_at, scheduled_for);
CREATE INDEX idx_automation_runs_history ON automation_runs(automation_id, scheduled_for DESC, sequence DESC);

-- scheduled_for orders the queue. Only timers use it as a deduplication key.
CREATE UNIQUE INDEX automation_timer ON automation_runs(automation_id, scheduled_for) WHERE source='scheduled';
CREATE INDEX automation_active ON automation_runs(automation_id, status);
CREATE INDEX automation_fifo ON automation_runs(scheduled_for, sequence) WHERE status='pending' AND NOT held;
-- +goose StatementBegin
CREATE TRIGGER automation_pause AFTER UPDATE OF enabled, archived_at ON automations
WHEN (OLD.enabled AND NOT NEW.enabled) OR NEW.archived_at IS NOT NULL BEGIN
    UPDATE automation_runs SET held=TRUE, status='pending', claimed_at=NULL,
        lease_expires_at=NULL, updated_at=NEW.updated_at
    WHERE automation_id=NEW.id AND status IN ('pending','spawning') AND NOT stop_requested
        AND (source='scheduled' OR NEW.archived_at IS NOT NULL)
        AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);
END;
-- +goose StatementEnd

-- Freeze any unresolved legacy backlog before a future resume.
UPDATE automation_runs SET held=TRUE, status='pending', claimed_at=NULL, lease_expires_at=NULL
WHERE status IN ('pending','spawning') AND automation_id IN (SELECT id FROM automations WHERE NOT enabled)
    AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id
        AND (stop_requested OR (OLD.automation_worker AND (standalone OR worktree_project_id<>'')))
        AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd

-- Prevent a project deletion cascade from erasing the only recovery record.
-- +goose StatementBegin
CREATE TRIGGER automation_worktree_active BEFORE DELETE ON automation_runs
WHEN OLD.worktree_project_id<>'' AND OLD.status IN ('spawning','running') BEGIN
    SELECT RAISE(ABORT,'worktree automation still active');
END;
-- +goose StatementEnd


-- +goose Down
-- Refuse a downgrade that would silently discard operator intent.
ALTER TABLE automations ADD COLUMN downgrade_guard INTEGER CHECK (archived_at IS NULL);
ALTER TABLE automations DROP COLUMN downgrade_guard;
ALTER TABLE automation_runs ADD COLUMN downgrade_guard INTEGER CHECK (
    source='scheduled' AND NOT stop_requested AND released_from IS NULL);
ALTER TABLE automation_runs DROP COLUMN downgrade_guard;
DROP TRIGGER automation_pause;
DROP TRIGGER automation_owner_delete;
DROP TRIGGER automation_worktree_active;

-- Preserve both directions of ownership, including a session reserved before
-- session_id was adopted. Dropping the old table clears the reverse FK.
CREATE TABLE run_owners (session_id TEXT PRIMARY KEY, run_id TEXT NOT NULL);
INSERT INTO run_owners SELECT id, automation_run_id FROM sessions WHERE automation_run_id IS NOT NULL;
CREATE TABLE replacement_runs (
    id TEXT PRIMARY KEY,
    automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    scheduled_for TIMESTAMP NOT NULL,
    session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','spawning','running','completed','failed')),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    claimed_at TIMESTAMP,
    lease_expires_at TIMESTAMP,
    started_at TIMESTAMP,
    finished_at TIMESTAMP,
    error_message TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    revision INTEGER CHECK (revision > 0),
    standalone BOOLEAN NOT NULL DEFAULT FALSE,
    held BOOLEAN NOT NULL DEFAULT FALSE,
    turn_result TEXT NOT NULL DEFAULT '',
    stage TEXT NOT NULL DEFAULT '',
    worktree_project_id TEXT NOT NULL DEFAULT '',
    repository_pins TEXT NOT NULL DEFAULT '',
    UNIQUE (automation_id, scheduled_for)
);
INSERT INTO replacement_runs (id, automation_id, scheduled_for, session_id, status, attempt_count, claimed_at,
    lease_expires_at, started_at, finished_at, error_message, created_at, updated_at,
    revision, standalone, held, turn_result, stage, worktree_project_id, repository_pins)
SELECT id, automation_id, scheduled_for, session_id, status, attempt_count, claimed_at,
    lease_expires_at, started_at, finished_at, error_message, created_at, updated_at,
    revision, standalone, held, turn_result, stage, worktree_project_id, repository_pins FROM automation_runs ORDER BY rowid;
DROP TABLE automation_runs;
ALTER TABLE replacement_runs RENAME TO automation_runs;
UPDATE sessions SET automation_run_id=(SELECT run_id FROM run_owners WHERE session_id=sessions.id)
WHERE id IN (SELECT session_id FROM run_owners);
DROP TABLE run_owners;
CREATE INDEX idx_automation_runs_dispatch ON automation_runs(status, lease_expires_at, scheduled_for);
CREATE INDEX idx_automation_runs_history ON automation_runs(automation_id, scheduled_for DESC, id DESC);

ALTER TABLE automations DROP COLUMN archived_at;
-- +goose StatementBegin
CREATE TRIGGER automation_pause AFTER UPDATE OF enabled ON automations
WHEN NEW.target IN ('standalone','worktree') AND OLD.enabled AND NOT NEW.enabled BEGIN
    UPDATE automation_runs SET held=TRUE, status='pending', claimed_at=NULL,
        lease_expires_at=NULL, updated_at=NEW.updated_at
    WHERE automation_id=NEW.id AND status IN ('pending','spawning')
        AND NOT EXISTS (SELECT 1 FROM sessions WHERE automation_run_id=automation_runs.id);
END;
-- +goose StatementEnd

-- A scheduler must capture the assigned turn and stop the owner first.
-- +goose StatementBegin
CREATE TRIGGER automation_owner_delete BEFORE DELETE ON sessions
WHEN OLD.automation_worker AND EXISTS (
    SELECT 1 FROM automation_runs WHERE id=OLD.automation_run_id AND (standalone OR worktree_project_id<>'') AND status IN ('spawning','running')
) BEGIN
    SELECT RAISE(ABORT,'automation still owns this session');
END;
-- +goose StatementEnd

-- Prevent a project deletion cascade from erasing the only recovery record.
-- +goose StatementBegin
CREATE TRIGGER automation_worktree_active BEFORE DELETE ON automation_runs
WHEN OLD.worktree_project_id<>'' AND OLD.status IN ('spawning','running') BEGIN
    SELECT RAISE(ABORT,'worktree automation still active');
END;
-- +goose StatementEnd
