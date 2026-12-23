-- +goose Up
-- Widen both executor constraints without disabling foreign keys. Restore
-- dependent rows before reinstalling the epoch and notification triggers.
DROP TRIGGER workflow_epoch;
DROP TRIGGER workflow_advanced;
DROP TRIGGER workflow_owner;
CREATE TEMP TABLE saved_owners AS SELECT * FROM workflow_owners;
CREATE TEMP TABLE saved_runs AS SELECT * FROM workflow_runs;
CREATE TEMP TABLE saved_history AS SELECT * FROM workflow_history;
CREATE TEMP TABLE saved_commands AS SELECT * FROM workflow_commands;
CREATE TEMP TABLE saved_signals AS SELECT * FROM workflow_signals;
CREATE TEMP TABLE saved_pins AS SELECT * FROM workflow_pins;
DROP TABLE workflow_pins;
DROP TABLE workflow_signals;
DROP TABLE workflow_commands;
DROP TABLE workflow_history;
DROP TABLE workflow_runs;
DROP TABLE workflow_owners;
CREATE TABLE workflow_owners (
 root TEXT PRIMARY KEY REFERENCES task_workflows(task_id) ON DELETE CASCADE,
 executor TEXT NOT NULL DEFAULT 'legacy' CHECK(executor IN ('legacy','simulation','engine')),
 run_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE workflow_runs (
 id TEXT PRIMARY KEY, root TEXT NOT NULL REFERENCES workflow_owners(root) ON DELETE CASCADE,
 epoch INTEGER NOT NULL, executor TEXT NOT NULL CHECK(executor IN ('simulation','engine')),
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
 run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE, revision INTEGER NOT NULL,
 source TEXT NOT NULL, recorded INTEGER NOT NULL, policy INTEGER NOT NULL,
 evidence BLOB NOT NULL, transitions TEXT NOT NULL, waits TEXT NOT NULL,
 PRIMARY KEY(run_id,revision), UNIQUE(run_id,source)
);
CREATE TABLE workflow_commands (
 effect_key TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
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
 run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE, signal_key TEXT NOT NULL, name TEXT NOT NULL,
 revision INTEGER NOT NULL, evidence BLOB NOT NULL, offered BOOLEAN NOT NULL,
 receipt TEXT NOT NULL DEFAULT '', PRIMARY KEY(run_id,signal_key)
);
CREATE UNIQUE INDEX workflow_delivery ON workflow_signals(run_id) WHERE receipt<>'';
-- The sealed copy has the run's lifetime, independent of path moves, deletion
-- of the originating file and the rolling per-path capture window.
CREATE TABLE workflow_pins (
 run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE, ref TEXT NOT NULL, artifact TEXT NOT NULL,
 session TEXT NOT NULL, path TEXT NOT NULL, version INTEGER NOT NULL, sha TEXT NOT NULL,
 content BLOB NOT NULL, PRIMARY KEY(run_id,ref)
);

INSERT INTO workflow_owners SELECT * FROM saved_owners;
DROP TABLE saved_owners;
INSERT INTO workflow_runs SELECT * FROM saved_runs;
DROP TABLE saved_runs;
INSERT INTO workflow_history SELECT * FROM saved_history;
DROP TABLE saved_history;
INSERT INTO workflow_commands SELECT * FROM saved_commands;
DROP TABLE saved_commands;
INSERT INTO workflow_signals SELECT * FROM saved_signals;
DROP TABLE saved_signals;
INSERT INTO workflow_pins SELECT * FROM saved_pins;
DROP TABLE saved_pins;

ALTER TABLE workflow_owners ADD COLUMN workflow_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN item TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN problem TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN brief TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_owners ADD COLUMN provisioned BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE workflow_owners ADD COLUMN assign BOOLEAN NOT NULL DEFAULT FALSE;
-- Materialized launch files are immutable inputs, independent of the
-- mutable checkout and of output artifact history.
CREATE TABLE workflow_inputs (
 root TEXT NOT NULL REFERENCES workflow_owners(root) ON DELETE CASCADE,
 position INTEGER NOT NULL, path TEXT NOT NULL, sha TEXT NOT NULL, content BLOB NOT NULL,
 PRIMARY KEY(root,position)
);
CREATE INDEX workflow_live ON workflow_owners(executor,provisioned);
-- +goose StatementBegin
CREATE TRIGGER workflow_owner AFTER INSERT ON task_workflows BEGIN
 INSERT INTO workflow_owners(root) VALUES(NEW.task_id);
END;
-- +goose StatementEnd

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
 UPDATE workflow_owners SET run_id='',assign=0 WHERE root=NEW.task_id;
END;
-- +goose StatementEnd

-- +goose Down
-- Revert only before the first real admission. Never strand an owner.
CREATE TEMP TABLE workflow_downgrade_guard (count INTEGER CHECK(count=0));
INSERT INTO workflow_downgrade_guard SELECT COUNT(*) FROM workflow_owners WHERE executor='engine';
INSERT INTO workflow_downgrade_guard SELECT COUNT(*) FROM work_queue_items WHERE json_extract(settings_json,'$.workflowRef') IS NOT NULL;
DROP TABLE workflow_downgrade_guard;
DROP TABLE workflow_inputs;
DROP INDEX workflow_live;
ALTER TABLE workflow_owners DROP COLUMN assign;
ALTER TABLE workflow_owners DROP COLUMN provisioned;
ALTER TABLE workflow_owners DROP COLUMN brief;
ALTER TABLE workflow_owners DROP COLUMN request_id;
ALTER TABLE workflow_owners DROP COLUMN problem;
ALTER TABLE workflow_owners DROP COLUMN item;
ALTER TABLE workflow_owners DROP COLUMN snapshot;
ALTER TABLE workflow_owners DROP COLUMN workflow_ref;
DROP TRIGGER workflow_epoch;
DROP TRIGGER workflow_advanced;
DROP TRIGGER workflow_owner;
CREATE TEMP TABLE saved_owners AS SELECT * FROM workflow_owners;
CREATE TEMP TABLE saved_runs AS SELECT * FROM workflow_runs;
CREATE TEMP TABLE saved_history AS SELECT * FROM workflow_history;
CREATE TEMP TABLE saved_commands AS SELECT * FROM workflow_commands;
CREATE TEMP TABLE saved_signals AS SELECT * FROM workflow_signals;
CREATE TEMP TABLE saved_pins AS SELECT * FROM workflow_pins;
DROP TABLE workflow_pins;
DROP TABLE workflow_signals;
DROP TABLE workflow_commands;
DROP TABLE workflow_history;
DROP TABLE workflow_runs;
DROP TABLE workflow_owners;
CREATE TABLE workflow_owners (
 root TEXT PRIMARY KEY REFERENCES task_workflows(task_id) ON DELETE CASCADE,
 executor TEXT NOT NULL DEFAULT 'legacy' CHECK(executor IN ('legacy','simulation')),
 run_id TEXT NOT NULL DEFAULT ''
);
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

INSERT INTO workflow_owners SELECT * FROM saved_owners;
DROP TABLE saved_owners;
INSERT INTO workflow_runs SELECT * FROM saved_runs;
DROP TABLE saved_runs;
INSERT INTO workflow_history SELECT * FROM saved_history;
DROP TABLE saved_history;
INSERT INTO workflow_commands SELECT * FROM saved_commands;
DROP TABLE saved_commands;
INSERT INTO workflow_signals SELECT * FROM saved_signals;
DROP TABLE saved_signals;
INSERT INTO workflow_pins SELECT * FROM saved_pins;
DROP TABLE saved_pins;

-- +goose StatementBegin
CREATE TRIGGER workflow_owner AFTER INSERT ON task_workflows BEGIN
 INSERT INTO workflow_owners(root) VALUES(NEW.task_id);
END;
-- +goose StatementEnd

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
