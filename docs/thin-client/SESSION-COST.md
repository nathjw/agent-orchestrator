# Claude Code Chat session cost

Status: implemented, validated and deployed. Scope: general sessions, project tasks and
orchestrators in Chat, initially Claude Code only. Terminal status lines stay as
configured. No desktop pricing credentials, script execution or pricing network
access is added.

The existing ACP path already persists Claude's USD result estimate. The owner's
`agent-sandbox-config/agents/octopus/config/status_line_pricing.py` supplies proxy
pricing, transcript/subagent accounting, cache tiers, subscription separation and
coverage warnings. Reuse that module on the daemon host rather than copying its
rates or parsing the ANSI status-line output.

An optional agent cost-read port and a read-only session API let the daemon
resolve the current native identity, account/config home, transcript and launch
environment. A bounded Python bridge imports the known module from Claude's
configuration home; it never executes `statusLine.command` or discovers a helper
from repository contents. Its caches live privately under AO data. Missing helpers/rates and partial
coverage remain explicit. Claude's own estimate is the fallback when the helper
defers. No pricing collector, external price catalogue or telemetry is enabled.

The shared Chat composer displays the host-scoped result beside context usage,
labels estimates, separates subscription value and explains incomplete coverage.
Unsupported harnesses do not request or display this feature. It refreshes every
one second while a turn runs, immediately when it settles or native usage
arrives, and every thirty seconds while idle. The existing native USD reading
bridges a short persistence delay. Unsupported older endpoints fall back quietly
to native cost, without repeated requests.

Live-estimate follow-up `0433b55d1c` also handles direct/all-Anthropic routes
whose helper defers to Claude's end-of-turn total. While a durable turn is
running (or no native total exists), the guarded bridge reuses the installed
helper's scanner and rates for an explicitly partial transcript estimate.
Measured cost can therefore appear before the first turn completes and rise
on subsequent polls. Claude must record usage before it can be priced; current
generation and unrecorded overhead can still be absent. The final native total
resumes its normal authority when available. Details, helper compatibility
seams and genuine-CLI/mock-provider evidence:
[LIVE-COST-AND-WORKTREE-REVIEW.md](LIVE-COST-AND-WORKTREE-REVIEW.md).

### Native cost during a long request

The pinned SDK's optional structured usage reader now supplies Claude's own
accumulated USD estimate between model calls. One AO prompt can contain many
such calls: cost no longer depends on the prompt ending or the helper knowing
the current model's price. Assistant/stream-stop events coalesce into an
asynchronous read; unchanged totals emit nothing. Native subagent and auxiliary
calls follow Claude's own accounting. This is an estimate, not an invoice, and
unfinished model output is only included when Claude records it.

Reads never block the message stream, allow one request at a time, and time out
after two seconds. Unsupported/malformed APIs fall back to the existing helper
and final-result path, with a generic diagnostic that omits provider errors.
Results from a closed/replaced controller or preceding final result are ignored.
The experimental SDK method is deliberately isolated in the pinned runtime
build patch; verify it whenever upgrading that runtime or Claude CLI.

Final native cost publishes immediately, before the slower SDK context query.
That later context-only update cannot overwrite a newer cost. The client also
shows a newer streamed native total while its cost API read retains an older
reading. A one-second running cost poll covers quiet tools where a usage-only
write does not trigger a conversation/activity refresh. An actual proxy/helper
total remains authoritative. No model rates,
provider credentials, provider calls or local execution move into the desktop.

The owner's ASB regression used `claude-opus-5-5`, absent from the installed
helper catalogue. In a real two-tool first prompt, native cost appeared at
2.258 seconds, increased at 5.611 seconds, and the turn ended at 18.505 seconds.
The separate scratch daemon used the rebuilt runtime; production stayed running.

## Configuration and meaning

ASB already has `~/.claude/status_line_pricing.py`, so no ASB/config repository
change is needed. On another host, install the same helper in the active
`CLAUDE_CONFIG_DIR` (default `~/.claude`), or its explicitly selected
`CLAUDE_USER_DIR`. Python 3 is optional: without it the native estimate remains
available when Claude reports one. The bridge applies user/project settings.env
and the daemon-resolved launch/account environment. It does not parse or execute
the configured status-line shell command. There is no desktop helper-path input.

The helper's proxy `/model/info` rates, model aliases, cache tiers, fast/geographic
premiums, native subagent transcripts and streaming deduplication stay in that
one external module. Route-level subscription annotations remain authoritative;
subscription value is separate from API spend. Missing rates/models and unrecorded
web overhead flag partial coverage. Unknown money is absent, distinct from zero.
This is an estimate, consistent with [Claude's SDK cost reporting](https://code.claude.com/docs/en/agent-sdk/cost-tracking), not billing or invoicing data.

The scope is the current Claude native conversation, not a project-wide sum of
independent AO workers/reviewers. Forked/inherited transcript accounting follows
the installed helper. Existing Terminal status-line code/configuration is untouched.
The module must retain its `estimate_cost(...)._asdict()` interface; an incompatible
upgrade fails gracefully to a warned native estimate. Reads are capped at three
seconds and 64 KiB of helper output; stderr/exception contents never reach the API.
Caches use owner-only directories under `AO_DATA_DIR/agent-runtime/claude-code/cost`,
separate from the Terminal status-line caches. No public pricing catalogue,
telemetry runtime or desktop execution authority is enabled.

## Commits and merge seams

- `235e869f36`: guarded native SDK costs between model calls and immediate final
  cost publication before the slower context snapshot.
- `c68998c514`: one-second quiet-turn refresh and freshness ordering between
  native chat readings and cost API responses, including lower/reset totals.
- `2e0cfd3ec6`: domain/optional agent port, Claude bridge, Session Manager/service
  delegation, `GET /api/v1/sessions/{sessionId}/cost`, generated API contract,
  shared composer meter and tests.
- `c3d0d1503e`: explicit rejection of the thin desktop's local-host sentinel;
  older unsupported daemons stop cost polling.
- `24a94091c0`: immediate post-turn/native-usage refresh.
- `39f9023f59`: helper route funding annotations override quota hints; helper
  exception redaction regression.
- `01275ed944`: retain native SSE cost while its database read catches up.
- `5d779f341f`: preserve proxy funding annotations even when the helper defers
  to Claude's USD total; direct subscriptions retain their quota-based label.

Keep native identity/config/account resolution in Session Manager and provider
logic in `adapters/agent/claudecode/session_cost.*`. The optional capability avoids
changing every harness or lifecycle fake. Keep HTTP requests host scoped and both
shared Chat composer placements in `ChatWorkspace.tsx`; unsupported harnesses,
Cloud and unscoped/local thin views do no pricing IO. The renderer formats money
but never calculates model prices or receives provider credentials. No migration
or shared ACP lifecycle change is needed. Preserve the external helper rather
than vendoring its evolving price tables into AO.

Full suite/native evidence, the host OOM recovery incident, and artifact hashes
are recorded in VALIDATION.md and DAEMON.md.
