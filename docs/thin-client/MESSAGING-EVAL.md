# Messaging refinement and evaluation

Authorized 2026-11-24 after inspection of `default-51` (orchestrator), `default-52`
(lead), and `default-53`/`default-54` (DeepSeek low / Sol xhigh).

## Baseline

All three requested-turn callbacks succeeded, accepted 1.65–1.94 seconds after
their turns ended. The lead's final report reached the orchestrator in 16 ms.
Three redundant manual updates created three extra lead turns. A formal child
callback waited 177 seconds behind useful synthesis started by a manual ping.
The lead repeatedly checked status/history and polished an approximate length
target to exactly 400 words. An old waiting checkpoint accompanied the done report.

## Plan

- Remove imperative routine task-agent update instructions. Teach that normal
  send wakes the recipient even with `--notify none`; reserve it for actionable
  information. Keep explicit opt-in/out and requested-turn completion semantics.
- Add explicit progress-only messaging: a durable timeline notice, with no
  provider input, turn, resume, controller wake or automatic response. Reject
  incompatible flags and unsupported targets before recording anything.
- Enrich callback inspection with queued/processing/finished facts, direct
  bounded result reads and registered artifact references. Keep exact request
  correlation rather than reading a session's latest unrelated output.
- Discourage routine status checks and exact word-count polishing for approximate
  requests. Preserve targeted factual cross-checking and explicit hard limits.
- Supersede obsolete checkpoints when a later done report is delivered, retaining
  their durable history and correct acknowledgement of every claimed record.
- Add an explicit, durable join for selected child requests and a lead synthesis
  turn, followed by automatic final reporting to its named caller. Preserve
  ordinary turn callbacks; do not infer task completion from idle/activity or
  implement a general workflow language. The owner confirmed this explicit join
  scope on 2026-11-24.

## Evaluation

Use a separate project with the default project's exact folder and settings,
leaving the original project and retained conversations untouched. Run the same
TLDR assignment/presets and measure request/callback counts, lead turns, manual
updates, delivery versus processing delays, artifact/report success and extra
polishing. Add a join evaluation that omits an LLM-authored final report to prove
automatic assignment delivery. Use local DeepSeek where suitable; preserve the
requested preset comparison. Test quiet progress with no inference, and failure,
retry/restart and lock/archive boundaries with deterministic tests. Build the
private daemon, evaluate in isolation on ASB, and preserve authentication, user
data and the desktop's remote-only security boundary. Record implementing commits
and exact coverage/results here and in the change ledger.

## Shipped behavior

Core implementation: `4e22b84d8fc5`. Native timeline coverage: `c5caf60e4e`.

- `ao send --progress --session SESSION --message 'Useful progress' --notify none`
  saves a turnless notice in the recipient's Chat timeline. It never submits
  model input or resumes the agent. Same-ID retries create one notice. Terminal
  targets and combinations with steering/completion options are rejected.
  Normal send still wakes its recipient, even with `--notify none`.
- `ao work get REQUEST` distinguishes callback pending, queued, processing,
  finished and joined states. `ao work result REQUEST` reads that request's exact
  turn result and registered artifact links, with bounded output and explicit
  truncation/source metadata. It never substitutes a newer unrelated turn.
- Before launching children, a Chat lead can register one saved synthesis:

  ```sh
  ao work join --request REVIEW-a --request REVIEW-b \
    --message 'Compare both reviews, save the synthesis, and return the result' \
    --notify on-completion
  # Launch the children using REVIEW-a / REVIEW-b as --request-id,
  # with --notify on-completion. Then end this initial lead turn.
  ```

  The join reserves those IDs transactionally, consumes their individual
  callbacks, queues one lead summary after both end, and automatically sends
  that summary turn's result/artifacts to the lead's tracked original caller.
  Use `--report-to SESSION` when no tracked caller exists. Choose unique IDs;
  a member may belong to only one join. There is no automatic response to the
  final callback and no LLM-authored `ao report --done` requirement for this
  joined synthesis. Ordinary worker final-report behavior remains available.
- All-role instructions explain steer versus queue, discourage routine pings,
  repeated status/transcript reads and sleep/poll waiters, and give the join and
  exact-result commands. Approximate lengths permit at most one check/trim;
  explicit hard limits still apply. Later done reports supersede older waiting
  checkpoints in the same delivery batch without deleting history or losing
  acknowledgements.

## Actual ASB evaluation

A separate daemon/data directory on ASB ran the new private bundle at loopback
port 3131. This allowed a new `messaging-eval` project to use the **exact same
`/data/workspace/default` folder**, role settings, bypass approvals and General
presets as `default`, without altering the original project or conversations.
Production stayed on PID `411488` throughout evaluation. Only settings and model
catalog configuration were copied into the empty evaluation database; no host
identity, pairing records or conversation history were copied. The isolated
process inherited the existing provider environment privately, without logging
credential values.

The original human request was repeated verbatim: start a lead session, have it
start DeepSeek low and Sol xhigh task agents for repository TLDRs, then synthesize
their results. No steering was needed. The orchestrator instructed its new lead
to use a join before launching children. Sessions `messaging-eval-1` through `-4`
completed with all four tracked requests successful. The lead read both exact
results, cross-checked concrete facts, and registered `combined-tldr.md`. The
daemon delivered `[AO assignment result]` and its artifact link automatically;
the orchestrator used it for the final human response.

| Observed work | Original run | New evaluation |
| --- | ---: | ---: |
| Total model turns | 11 | 7 |
| Lead turns | 6 | 2 |
| Manual inter-agent pings | 3 | 0 |
| Lead roster checks | 4 | 0 |
| Lead transcript reads | 2 | 0 |
| Word-count command calls | 5 | 0 |
| Manual done reports | 1 | 0 |
| Elapsed time | 6m30s | 4m07s |

This is one behavior evaluation, not a statistical speed benchmark: the prompt,
folder and settings were identical, but generated child briefs differed (the
new run requested 150–250 words rather than 250–400). The reduction in redundant
turns and calls is directly observable; the entire wall-time difference cannot
be attributed solely to these changes.

The final synthesis's parent callback was accepted 1.763 seconds after its turn
ended and started processing 11 ms after queuing. Child results
were recorded within 0.414–0.970 seconds, then consumed by the join about one
second later. No minutes-long callback backlog or stale checkpoint accompanied
the synthesis. The final automatic result was verified without any manual done
report. A separate real progress-only check sent the same notice twice: one
activity persisted and the recipient stayed at **one turn / eight messages**.

Private evidence remains under `/tmp/ao-messaging-eval` on the build host and
`/data/.config/harness/orchestrator/messaging-eval-20261124` on ASB. Raw provider
history is not committed. The retained evaluation data includes the registered
artifact and request records; it is separate from production data.

## Merge seams and limits

- `coordination/{service,join,inspection}.go` owns durable execution, immutable
  replay frames, exact-turn result reads and callback inspection. The daemon
  adapter records progress directly as a system activity, with no messenger
  or controller call. `agent.progress` is a display-only timeline event.
- Migration `20261124123854815_coordination_join_members.sql` adds join member
  bindings and saved dispatch text. Keep reservation atomic with the work row.
  Regenerate sqlc output from its queries; do not hand-edit generated files.
- Preserve CLI HTTP boundaries, strict/bounded DTOs, generated OpenAPI/TS types,
  `ao_local` instructions and report-coalescing guard. Upstream command telemetry
  classification includes the new paths only for preserved upstream tests;
  private telemetry remains disabled.
- Joins currently require a Chat lead and 1–16 members. Missing declared IDs
  stay visibly unsubmitted; failed/interrupted members produce an honest
  synthesis rather than becoming successes. A stopped/read-only lead is not
  restarted. Existing locks, archives, approval and native delivery fences hold.
- Register before launching children; late registration cannot retract an
  already accepted callback. The join watches selected prompt/turn requests,
  not all future agent work, task completion or PR merge state. It is not a
  workflow language. Persisting the exact dispatch frame makes retries stable
  even if artifact metadata changes or the daemon restarts.
- This adds no desktop IPC, local execution, Cloud/telemetry/update capability,
  authentication exemption or network-facing listener. Artifact references use
  the existing authenticated remote artifact route and confined paths.

Full test/native evidence and the production rollout are recorded in
[VALIDATION.md](VALIDATION.md) and [DAEMON.md](DAEMON.md).

## CLI guidance follow-up (2026-11-25)

The owner's repeat used `default-55` through `default-58`: seven turns, four
successful requests and final callback acceptance 1.297 seconds after synthesis.
The orchestrator first made an empty JavaScript `tools.ao` probe, then used valid
shell commands. No CLI syntax retry or messaging failure occurred. The owner
authorized guidance changes for efficient AO/harness use only, leaving the
agents' approach to their actual assignments unchanged.

Implementation `75082fdfc4`:

- Standing instructions and the installed catalog identify `ao` as an executable
  on PATH, invoked through the harness shell/exec tool, with an immediate example.
  Existing environment IDs identify the current scope; supplied recipes need
  no speculative tool discovery or routine help lookup.
- The orchestrator's shared role guide correctly identifies `ao status` as
  daemon-health diagnostics. Its worker-discovery step uses session listing.
  Runnable delegation/message examples include the explicit notification choice.
- The worker report section and installed report/work guides explicitly exempt
  joined synthesis from manual done reports. Delegators ask joined leads to
  register artifacts and return the final response, allowing automatic delivery.
- Join examples use lead-session and assignment prefixes for host-wide child
  request IDs. New assignments choose fresh labels; exact retries retain IDs.

Merge seams are text in the existing coordination/role templates, the Copilot
delegation reminder and embedded CLI guides. This changes no CLI/API behavior,
storage, listener, desktop code, permissions or model task strategy. The daemon
bundle carries both the compiled prompts and installed guides; the existing
ACP/tmux runtime can be reused. Fresh agent launches use the new standing text;
already running native processes keep their loaded instructions. See the
validation and deployment records for delivery evidence.

## Artifact handoff guidance (2026-11-25)

The next owner run (`default-59`–`default-62`) again completed its saved join, but
the orchestrator rediscovered documented commands and explicitly delegated final
files under `/tmp/opencode`. Both children followed those paths and returned
confirmations without registration. Only the lead moved/registered its combined
file. The error originated in the delegation brief, not artifact storage.

Implementation `422785f946` gives every role an explicit write/register/link
contract. For a requested file, write directly in the session's supplied root,
run `ao artifact add FILENAME` before finishing, and return its registered link.
A parent-provided `/tmp` or other session path does not redefine that root.
Delegators provide filenames and the contract instead of inventing shared paths;
readers use exact work results and `ao artifact read --session`, not filesystem
guesses. Scratch/transient render inputs retain their existing `/tmp` behavior.

The artifact prompt now receives the actual project ID and emits a fully
resolved, escaped session-owned example link, including standalone sessions.
The same registration requirement is explicit on additional-agent launch and
restore. The final artifact section also preserves the joined-synthesis exception
to manual done reports. Command discovery is limited to uncovered operations or
actual command errors; supplied recipes and known preset names execute directly.

Merge seams: the private artifact section and its one caller, private coordination
instructions and the embedded catalog/artifact/task-agent/work guides. The
preserved upstream artifact text remains. No API/schema, filesystem authority,
permissions, automatic registration, desktop code or assignment strategy changed.
The owner's original files/history were retained for diagnosis. Validation and
isolated ASB handoff evidence are recorded in VALIDATION.md.

The focused real handoff used a separate ASB daemon/data directory and project
`artifact-eval`, with the same source folder and role settings. The human test
asked for two DeepSeek low task agents to produce small `report.md` files and a
lead to combine them. The parent and lead supplied the correct own-directory /
register / return-link brief without correction. Both children and the lead
explicitly registered `report.md` in three distinct owning-session directories.
All three files were read through the scoped artifact API; four work requests
and seven turns completed, with automatic final delivery. There were zero
`tools.ao` probes and zero guide/help reads across shell and non-shell inputs.
No Markdown deliverable was written to `/tmp`. The lead used exact work results
and scoped artifact reads, with single artifact-list checks as well.

Owned agents and the isolated daemon were stopped after verification; histories,
artifacts and verification remain under
`/data/.config/harness/orchestrator/artifact-eval-20261125`. Private audit/build
evidence is in `/tmp/ao-artifact-guidance-audit`. Production stayed on PID
`515874` throughout evaluation. This is one focused handoff test, not an evaluation
of repository-analysis strategy or every model. Production delivery is recorded
separately in DAEMON.md.
