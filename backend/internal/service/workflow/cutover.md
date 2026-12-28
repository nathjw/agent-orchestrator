# Implementation release and recovery

**Release verification pending.** Upgrade supported pre-series stores directly
to the combined build. No intermediate deployment or pilot is required.
Default resolves to `ao.implementation@1`. Published choices keep their
pinned versions. The [dispatch inventory](implementation.md) lists the
remaining services. There is no alternate executor or downgrade switch.

## Before changing a host

1. Record the installed daemon and client versions, data directory, projects
   and standalone tasks. Pause new submissions, scheduled launches and queue
   admissions. Record the prior running and lane settings. Keep existing holds.
   Allow accepted inputs, review publications, merge requests, lane receipts
   and shutdown callbacks to settle. Record the request, owner, PR URL and
   head for each remaining action. Verify uncertain outcomes with the original
   receiver. Stop for unresolved writes. Never issue a second write as a probe.
2. Stop the daemon cleanly. Back up the exact prior build and complete AO
   state together, including SQLite and any sidecars, settings, keys,
   attachments, artifacts and referenced workspaces. Preserve access controls.
   Restore to a separate, isolated location with external actions disabled.
   Verify file integrity, database integrity and the inventory against the
   original. Never start two daemons against the same store.
3. On a stopped copy, run these read-only checks with
   `sqlite3 -readonly /path/to/copy/ao.db`. Save the results securely.
   Include released items, historical tasks and prior runs with unsettled
   receipts. Compare again after upgrade.

```sql
PRAGMA integrity_check;
SELECT s.project_id, s.id, t.lifecycle, t.epoch, o.executor, o.workflow_ref,
       o.run_id, o.provisioned, o.problem
FROM sessions s JOIN task_workflows t ON t.task_id=s.id
LEFT JOIN workflow_owners o ON o.root=s.id
WHERE s.kind='worker' AND s.task_parent_id IS NULL
  AND s.task_type IN ('','implementation') AND s.is_task_preparation=0;
SELECT project_id, id, lane_id, state, phase, lead_session_id, pr_cycle,
       dispatch_accepted, json_extract(settings_json,'$.workflowRef'), error
FROM work_queue_items;
SELECT r.root, r.id, r.epoch, c.effect_key, c.status, c.superseded
FROM workflow_commands c JOIN workflow_runs r ON r.id=c.run_id
WHERE c.status NOT IN ('settled','retired');
SELECT root FROM workflow_runs WHERE active GROUP BY root HAVING count(*)>1;
```

## Upgrade and verify

Start one candidate daemon with admissions still quiesced. Startup inventories
owners before queue recovery. Interrupted adoption resumes from durable state.
Check logs for `Implementation ownership deferred` and `Implementation needs
reconciliation`, then inspect **Run**, queue errors and task next actions.
Expect one owner per eligible root, at most one active run, unchanged approvals,
policy and holds, and no repeated opening. Held or blocked work can lack a run.
An unbound approval requiring review stays pending until a person checks and
saves the selection. History stays passive on restore. Explicit reopen starts
a fresh cycle. Resolve unknown provider outcomes against the original request
and head using [receipt recovery](../../../../docs/workflows.md#read-a-run-and-recover-a-receipt).
For an older unconfirmed merge, check the provider and refresh settlement or
have the owner revoke consent. Never edit owner or receipt rows.

Before release, record candidate hashes and host identities. On disposable
fresh and upgraded hosts, connect Desktop remotely, pair Android independently
and check the CLI. Verify omission, Default, explicit built-in and a pinned copy
against preview, approval and Run, including narrow and unfolded screens.
With separate authority, verify a real direct and queued default journey.
Capture the opening receipt, review and correction per head, one authorised
provider merge per journey, settlement, lane release and a normal follow-up.
Exercise refusal and lost acknowledgement with controlled receivers. Hold
release for missing critical evidence, duplicate or stranded work, changed
authority, lost holds, a broken default or competing dispatch. Resume prior
admissions only after the comparison and release approval.

## Recovery

Quiesce again and stop the candidate. Preserve its state and audit external
effects since backup against provider, agent and queue receipts. Resolve each
difference before restoring the matched prior build and state. If the restored
state could replay an accepted action, keep execution stopped for manual
reconciliation. Recheck inventory, holds and clients before resuming.

## Evidence for this change

- Linux source build `98cbed82cbe2`, based on `bdfea71f1e`. The controlled suite passed during development. The final build passed focused daemon, upgrade, merge and recovery reruns, Go build and vet, and API and SQL drift checks. Run
  `bash scripts/workflow-acceptance.sh controlled` from the repository root.
  The controlled suite exercises direct and queued delivery, native and copied
  workflows, manual release, stale callbacks, merge races, recovery and
  composition. The scratch daemon uses isolated homes, loopback and the CLI.
- `TestImplementationDirectUpgrade` uses the migration ceiling from
  `4881dd9156`, [pre-series rows](testdata/pre-cutover.sql) and a real
  published copy. It interrupts adoption, restarts three times and restores
  a stopped backup to a separate directory. It checks integrity, owners,
  conversation history, queue receipts, holds, consent and explicit reopening.
  The fresh daemon test starts without a database.
- Desktop and Android workflow tests and typechecks passed with controlled data.
  Installed candidate pairing, a full prior-build restore rehearsal with all
  required files, and real direct and queued provider receipts remain release
  blockers. No live host or billable trial was used for this evidence.
