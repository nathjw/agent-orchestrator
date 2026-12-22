-- +goose Up
CREATE TABLE workflow_owners (
 root TEXT PRIMARY KEY REFERENCES task_workflows(task_id) ON DELETE CASCADE,
 executor TEXT NOT NULL DEFAULT 'legacy' CHECK(executor IN ('legacy','simulation')),
 run_id TEXT NOT NULL DEFAULT ''
);
INSERT INTO workflow_owners(root) SELECT task_id FROM task_workflows;
-- +goose StatementBegin
CREATE TRIGGER workflow_owner AFTER INSERT ON task_workflows BEGIN
 INSERT INTO workflow_owners(root) VALUES(NEW.task_id);
END;
-- +goose StatementEnd

CREATE TABLE workflow_snapshots (
 digest TEXT PRIMARY KEY, graph TEXT NOT NULL
);
-- +goose StatementBegin
CREATE TRIGGER workflow_snapshot_frozen BEFORE UPDATE ON workflow_snapshots BEGIN
 SELECT RAISE(ABORT,'immutable workflow snapshot');
END;
-- +goose StatementEnd

CREATE TABLE workflow_runs (
 id TEXT PRIMARY KEY, root TEXT NOT NULL REFERENCES workflow_owners(root),
 epoch INTEGER NOT NULL, executor TEXT NOT NULL CHECK(executor='simulation'),
 snapshot TEXT NOT NULL REFERENCES workflow_snapshots(digest),
 policy INTEGER NOT NULL, item TEXT NOT NULL, cycle INTEGER NOT NULL,
 generation INTEGER NOT NULL, item_revision INTEGER NOT NULL,
 contract TEXT NOT NULL, checkout TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 0, active BOOLEAN NOT NULL DEFAULT TRUE,
 blocked BOOLEAN NOT NULL DEFAULT TRUE, continuation BOOLEAN NOT NULL DEFAULT FALSE,
 deadline INTEGER NOT NULL DEFAULT 0, checkpoint BLOB NOT NULL
);
CREATE UNIQUE INDEX workflow_dispatch_owner ON workflow_runs(root) WHERE active=1;
CREATE INDEX workflow_queue_owner ON workflow_runs(item,cycle);
CREATE TABLE workflow_history (
 run_id TEXT NOT NULL REFERENCES workflow_runs(id), revision INTEGER NOT NULL,
 source TEXT NOT NULL, recorded INTEGER NOT NULL, policy INTEGER NOT NULL,
 evidence BLOB NOT NULL, transitions TEXT NOT NULL, waits TEXT NOT NULL,
 PRIMARY KEY(run_id,revision), UNIQUE(run_id,source)
);
CREATE TABLE workflow_commands (
 effect_key TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES workflow_runs(id),
 revision INTEGER NOT NULL, superseded BOOLEAN NOT NULL DEFAULT FALSE, path TEXT NOT NULL, request BLOB NOT NULL, request_hash TEXT NOT NULL,
 resource TEXT NOT NULL, final BOOLEAN NOT NULL, status TEXT NOT NULL
 CHECK(status IN ('gate','pending','claimed','checking','inspection','settled','retired')),
 generation INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL DEFAULT 0,
 decision_id TEXT, receipt BLOB, UNIQUE(run_id,decision_id)
);
CREATE INDEX workflow_command_wake ON workflow_commands(status,expires);
CREATE INDEX workflow_command_history ON workflow_commands(run_id,revision);
CREATE UNIQUE INDEX workflow_writer ON workflow_commands(resource)
 WHERE resource<>'' AND status IN ('claimed','checking','inspection');
CREATE TABLE workflow_signals (
 run_id TEXT NOT NULL REFERENCES workflow_runs(id), signal_key TEXT NOT NULL, name TEXT NOT NULL,
 revision INTEGER NOT NULL, evidence BLOB NOT NULL, offered BOOLEAN NOT NULL,
 receipt TEXT NOT NULL DEFAULT '', PRIMARY KEY(run_id,signal_key)
);
CREATE UNIQUE INDEX workflow_delivery ON workflow_signals(run_id) WHERE receipt<>'';
-- The sealed copy has the run's lifetime, independent of path moves, deletion
-- of the originating file and the rolling per-path capture window.
CREATE TABLE workflow_pins (
 run_id TEXT NOT NULL REFERENCES workflow_runs(id), ref TEXT NOT NULL, artifact TEXT NOT NULL,
 session TEXT NOT NULL, path TEXT NOT NULL, version INTEGER NOT NULL, sha TEXT NOT NULL,
 content BLOB NOT NULL, PRIMARY KEY(run_id,ref)
);

-- +goose StatementBegin
CREATE TRIGGER workflow_advanced AFTER UPDATE OF revision ON workflow_runs BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,id,'session_updated',json_object('workflowRun',NEW.id,'revision',NEW.revision),
 strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM sessions WHERE id=NEW.root;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER workflow_epoch AFTER UPDATE OF epoch ON task_workflows WHEN NEW.epoch<>OLD.epoch BEGIN
 UPDATE workflow_commands SET superseded=1,
  status=CASE WHEN status IN ('gate','pending') THEN 'retired' ELSE status END
 WHERE run_id IN (SELECT id FROM workflow_runs WHERE root=NEW.task_id AND active=1)
 AND status NOT IN ('settled','retired');
 UPDATE workflow_runs SET active=0,blocked=0,continuation=0,deadline=0 WHERE root=NEW.task_id;
 UPDATE workflow_owners SET run_id='' WHERE root=NEW.task_id AND executor='simulation';
END;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE TRIGGER prevent_workflow_loss BEFORE DELETE ON workflow_runs BEGIN
 SELECT RAISE(ABORT,'retained workflow runs');
END;
-- +goose StatementEnd
DELETE FROM workflow_runs;
DROP TRIGGER prevent_workflow_loss;
DROP TRIGGER workflow_epoch;
DROP TRIGGER workflow_advanced;
DROP TABLE workflow_pins;
DROP TABLE workflow_signals;
DROP TABLE workflow_commands;
DROP TABLE workflow_history;
DROP TABLE workflow_runs;
DROP TRIGGER workflow_snapshot_frozen;
DROP TABLE workflow_snapshots;
DROP TRIGGER workflow_owner;
DROP TABLE workflow_owners;
