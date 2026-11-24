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
  implement a general workflow language. Confirm the intended join scope while
  implementing independent refinements.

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
