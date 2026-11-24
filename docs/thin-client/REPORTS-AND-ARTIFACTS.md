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
