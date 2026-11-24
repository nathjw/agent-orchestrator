# Prompt reporting and remote artifacts

Accepted goal, 2026-11-24: diagnose the default project's TLDR workflow, make
agent communication explicit, remove the demonstrated report delay, and restore
artifact viewing/actions in the thin desktop.

## Observed evidence

- Orchestrator `default-46` spawned lead `default-47` with on-completion.
  Its requested turn ended at 00:19:21 UTC after starting two agents and yielding;
  the callback was accepted at 00:19:22. This was a waiting turn, not final work.
- Agents `default-48` and `default-49` completed at 00:20:17 and 00:19:43;
  their lead callbacks were accepted about one second later. The deterministic
  requested-turn path behaved as designed.
- The lead tried to put its full synthesis in a report, exceeded the 1,000-character
  note limit, tried incompatible positional arguments, then tried registering
  `/tmp/opencode/tldr-synthesis.md` outside its artifact root. It discovered the
  correct location, registered a Markdown deliverable and compressed the note.
- Its successful report at 00:23:42.213 was silent in the CLI. The agent looked
  for logs/files to prove acceptance and tried unsupported `--json`/artifact-list
  command forms. The report was deliberately due at 00:28:42.213 and acknowledged
  at 00:28:42.362: the five-minute settlement window caused the observed delay.
- Its registered `tldr-synthesis.md` has a native `ao-preview-artifact` URL.
  Remote hydration rewrites it onto a separate preview origin, which the thin
  renderer correctly refuses. That breaks reads, copy and editing availability.
  The file exists and is registered; no live artifact needs rewriting.

## Intended changes

1. Private `ao_local` done reports become due immediately through the existing
   durable coordinator. Preserve ordinary upstream batching, idempotency,
   approval/input fences and retry behavior. A report never terminates a session.
2. CLI reporting prints a saved/queued receipt with its ID. Give agents supported
   read-only report/artifact lookup commands, with compatible JSON read flags,
   preserving HTTP error envelopes and bounded content reads.
3. Every private agent gets concise instructions explaining its recipient,
   turn-end callbacks versus final completion, a short report note plus a full
   registered deliverable, its actual artifact root, safe lookup and no polling.
   Extra tabs report to their lead, workers to their project orchestrator, and
   orchestrators to the human. Do not revive browser/HTML-render instructions.
4. Rewrite only validated, session-owned artifact URLs onto the existing
   connected host's token-bearing API path. Keep the renderer allowlist, CSP,
   IPC surface and local-execution exclusions. Preserve relative image assets,
   read/edit/copy/feedback, version preview/restore and delete through existing
   remote APIs. Unsupported local filesystem/Cloud/browser actions stay absent.
5. Add meaningful tests, actual isolated Electron artifact flows, and ASB
   scratch-daemon checks for prompt done-report delivery. Read the live report
   and artifact for diagnosis only. Document exact gaps and implementing commits,
   push cohesive changes, rebuild the thin client and safely update the private
   daemon after backup without changing existing user artifacts or presets.

No change to the requested-turn completion unit, automatic reviewer workflow,
primary/secondary listener authentication, or provider/model stack is required.

## Implementation and upstream merge points

- `404c2c7639`: only the private `ao_local` profile makes a done report due at
  creation. The existing report coordinator still owns durable delivery,
  idempotency, busy/input/approval fences and retries. Ordinary upstream keeps
  its five-minute settlement window; informational batching is unchanged.
- The same commit adds a visible `ao report` saved/queued receipt and `--json`,
  `ao report list`, `ao artifact list`/`ls`, and bounded UTF-8 `ao artifact read`.
  Lists default to the invoking session; `--project` selects project reports and
  `--session` selects another agent's artifacts. All access uses existing daemon
  HTTP routes. Raw file reads preserve API error envelopes and are limited to
  4 MiB; no CLI storage or arbitrary URL/filesystem access is added.
- Standing instructions name an additional agent's actual lead on spawn and
  restore, give every private session its actual artifact directory, registration
  and short-note/full-artifact recipe, and explain turn callbacks versus final
  assignment reports. Reviewer instructions point to their existing exact
  `ao review submit` command rather than worker reports. Existing running model
  context is not rewritten; instructions are supplied at spawn/restore.
- CLI compatibility accepts `--json` on already-JSON work and task-agent lists,
  the forms attempted in the observed history. Embedded `using-ao` references
  document supported reads. Worker session-link guidance explicitly allows
  registered artifact links while continuing to forbid action routes.
- `6d9ccc6ae4`: private `thin:preview` maps only a matching session's native
  artifact URL onto its connected host's existing token-bearing raw-file API
  route. Shared `RemoteRegistry.apiBase` and exported preview-host encoding are
  small upstream seams; normal desktop preview behavior is unchanged.
- Shared renderer artifact-root/image helpers preserve a remote API prefix and
  `source=artifact&raw=true`, so relative images work in thumbnails, the main
  viewer and version previews. Native desktop preview origins retain their
  existing behavior. Remote HTML stays source; no iframe, Cloud share, download,
  desktop filesystem or execution authority is added. The renderer network
  allowlist and trusted-frame IPC checks are unchanged.
- Native test follow-ups through `c365f38384` cover artifact links, relative
  images, copy, edit, version preview/restore and confirmed delete. Test fixtures
  mirror the actual flat version response. Menu focus is explicit; clipboard
  snapshots stay inside Electron and are reconstructed as writable items before
  restoration, as required by the installed Electron API.

## Verification and delivery

- Full ordinary-profile suites pass for CLI, report service, skill assets,
  telemetry metadata, session manager and reviewer. Focused private-profile
  report/CLI/prompt/reviewer tests pass, as do affected private race checks.
  The pinned golangci-lint v2.14.0 check reports zero new issues.
- Frontend typecheck and 534 affected UI/transport/security tests pass. The root
  and isolated lab packages have identical `app.asar` SHA-256
  `e3321edba1357303efef040f981c6439ea7c5e345d096881ae7e067303c398b2`.
  The thin audit passes with no excluded runtimes or SDK modules.
- The complete native Electron smoke passes with OS sandboxing enabled, zero
  unexpected renderer errors, all existing thin regressions, and artifact view,
  relative images, copy, edit, history, restore and confirmed delete. Evidence:
  `/var/tmp/ao-max-validation/ao-thin-smoke-evidence-4uhG7j`;
  `remote-artifact.png` shows the restored Markdown viewer. The fixture
  deliberately returns one provider-switch HTTP 409 to test error presentation.
- Real local-model ASB test: scratch orchestrator `task-agent-validation-28`, lead
  `-29`, and agents `-30`/`-31` ran using local DeepSeek through OpenCode. Both
  child callbacks were accepted about one second after their turns ended. The
  lead registered one deliverable, submitted one done report, and saw its saved
  receipt. The orchestrator received it and read the artifact through the CLI.
  Report creation at 01:12:31.089358963 UTC and acknowledgement at
  01:12:31.113473441 UTC give **24.115 ms**, replacing the fixed 300-second wait.
  Timing is verified from the read-only durable outbox: the public report-list
  DTO intentionally does not expose delivery/acknowledgement fields.
- Scratch sessions were stopped/archived with histories retained, project
  configuration restored, and the isolated daemon shut down. The user's default
  project and original TLDR artifact were used only for read-only diagnosis.
- Deployed `ao_local` bundle source:
  `6d9ccc6ae4c47d2cb49b19d7c35046e869b2564a`. Archive SHA-256:
  `2c15b70d21cd6cf31b40891213551ee3735674c068d01bb1c10afb1323ac139d`.
  Executable SHA-256:
  `aa4b367c3923072da89199f8243ba40088794ae0288b3837eb0721afefaa8e7a`.
  A fresh idle-state guard and consistent SQLite backup preceded activation;
  backup: `private-update-backups/reports-artifacts-20261124T011512Z` under the
  sandbox daemon data directory. Health, executable, identity, settings/presets,
  project configurations and existing IDs were verified after activation:
  70 sessions, 8 projects, 580 messages, 135 turns, 1,799 activities, 3 work
  requests and 12 reports. The original 3,669-byte TLDR file's hash and raw API
  read are unchanged; the existing desktop SSH forward still reaches the host.

### Validation limits

The entire `go test -tags ao_local` upstream suite is not compatible with the
private profile: retained upstream tests require excluded browser/start/Cloud/
telemetry behavior and the full desktop prompt. Complete affected ordinary
suites plus focused private/race checks are the passing validation boundaries;
no excluded feature was restored to satisfy those upstream assumptions. Native
verification is Linux only; no publishing or other-OS release checks were run.
