# Host process cleanup

The thin desktop sends lifecycle requests to the authenticated host daemon. It
does not own or launch the host's processes. Closing the desktop or disconnecting
from a host leaves that host's work running.

## Lifecycle behavior

| Event | Host behavior |
| --- | --- |
| A normal Chat turn finishes | Keeps the conversation ready for follow-up work. A persistent conversation can have an `ao chat-host`, a harness process, and harness helpers. |
| An ordinary Chat session becomes idle | The private `ao_local` daemon enables idle hibernation at every boot. After ten idle minutes, the existing 30-second sweep can release eligible providers. The next message resumes their native conversation. |
| A review finishes | The existing one-minute review sweep retires its Chat provider once the controller, durable work and provider-owned background work are quiescent and no running pass remains for that exact reviewer identity. Results and readable Chat history remain available. |
| A human explicitly resumes a reviewer | Keeps that controller available across idle sweeps for reading, composing and follow-up delivery, including review passes reusing it. Replacement or explicit archive ends this exemption. History/context inspection alone starts no provider. |
| The daemon restarts | Recovers unfinished reviews or Chat turns with their saved harness, model and approval settings. Settled reviewer runtimes are not recreated automatically; detached hosts with unverified background work retain ownership. Hosts belonging to archived or missing workers are excluded from recovery ownership. Ordinary session reconnection is preserved. |
| An extra agent is locked or archived | Fences new work, stops its controller/runtime and owned shells, and retains history. Unlock/restore reveals the saved agent without starting it. |
| A task/session is archived, including merge lifecycle cleanup | Stops its additional agents, its Chat provider or Terminal runtime, reviewer resources, and owned auxiliary resources. Dirty worktrees are preserved by the existing cleanup guards. |
| A Chat shutdown fails during task archive | Returns the failure and preserves the session/workspace for retry instead of reporting successful archival while a provider may remain alive. |

Idle hibernation keeps orchestrators, viewed conversations, unfinished turns,
queued messages, approvals and provider-reported background commands running.
Providers that cannot prove background work is absent remain alive. The private
default uses the existing settings override for the current daemon lifetime;
upstream builds retain their opt-in default. Ten minutes preserves the existing
warm-conversation policy; a turn ending alone is not task archival.

Explicit reviewer Resume is a hold for the current live generation in this daemon
lifetime. It is separate from automatic recovery and does not change the private
idle policy for ordinary sessions. The hold expires when its runtime generation
changes. Only the user-facing reviewer Resume action grants it. Worker restore
and reviewer switching can reopen saved history without granting a hold, including
when the reviewer is already alive; completed providers remain eligible for
retirement. Ordinary automatic reviewers remain eligible too.

Successful reviewer retirement clears durable controller ownership as well as
the runtime handle. A stopped review therefore does not keep harness maintenance
blocked. Active work, unconfirmed shutdown and explicitly resumed controllers
retain their ownership; saved conversation identity and history remain available.

Automatic reviewer retirement uses the provider's existing `CanHibernate` check.
Running background terminals/tasks, inventory errors and unsupported checks retain
the provider. Inventory runs outside the start/stop gate; retirement then rechecks
the controller generation, sends and durable work so an earlier inventory cannot
authorize stopping a replacement or a newly completed follow-up. The native
hibernation stop preserves conversation history for later Resume.

The ACP transport always exposes that interface. A binding without a configured
background inventory returns false, so automatic reviewer retirement and idle
hibernation leave its provider running. This includes native ACP bindings such as
OpenCode 2 and DSH until they supply a supported inventory. Explicit archive/Stop
still releases their owned provider. The private ten-minute idle policy remains
enabled; interface presence alone never establishes background quiescence.

A panel that cannot advance does not block cleanup for unrelated reviewers.
The sweep attempts the remaining panels and independent retirement, then returns
their errors together. Failed panel work keeps its existing ownership guards.

Without a controller, provider-owned work is unverified. Automatic cleanup keeps
the saved host and ownership and does not start a completed runtime just to inspect
it. A previously admitted retirement is the exception: before closing its transport,
the daemon journals the affirmative inventory decision and captured owner, controller
generation and authenticated host identity. If shutdown fails after events close,
later sweeps (including after daemon restart) retry that same host without restoring
the completed runtime. Unknown cold hosts and providers without inventory are never
admitted by recovery. Normal unfinished-work recovery still applies. Explicit Resume can reconnect;
explicit archive uses the authenticated owned-host shutdown path even without an
in-memory controller. Older providers that cannot verify background quiescence
remain subject to explicit lifecycle cleanup.

Retirement permits five shutdown attempts with one-, two-, four- and five-minute
retry delays and bounded host calls. Exhaustion retains ownership and records a
readable controller error asking for Resume or archive, with no diagnostic agent
work. Explicit Resume cancels the old intent before native launch; generation
changes, new turns/passes and archive invalidate it durably. A replacement host
cannot be stopped by the old intent. Confirmation and generation-fenced SQLite
settlement clear only the retired ownership, retaining native conversation state.
The journal stores a host-instance hash rather than its bearer credential.

Provider shutdown uses the existing graceful stop and forced-stop fallback.
Unix hosts signal the owned process group, allowing the harness to clean up its
own command groups. Windows hosts use the existing kill-on-close Job Object for
provider descendants. These boundaries do not promise to reap deliberately
detached processes that escape host ownership. Failed or unknown probes never
establish death. No process-name-wide kill or desktop execution authority is
introduced.

## Implementation and validation plan

1. Reproduce private-profile startup defaults and archive shutdown-error loss.
2. Inspect host process ownership without stopping unrelated work; correlate
   persistent reviewer hosts with startup recovery and completed review state.
3. Stop recovering finished reviewers and retire idle finished reviewer providers
   through existing worker locks, typed ownership and the normal review sweep.
4. Preserve unfinished primary drafts, supporting reviews and synthesis through
   exact reviewer-ID running-pass checks. Keep saved conversations readable.
5. Verify both build profiles, reviewer/panel/recovery suites, archive/lock tests,
   existing process cleanup tests, build, vet and pinned lint. Record native OS
   and disabled CI gaps in the PR; do not deploy as validation.

Preserve these seams on upstream merges: `persistentChatHostKeepSet`, reviewer
recovery and sweep retirement, retained Chat surfaces, private settings defaults,
and session archive shutdown-error propagation. The additive retirement-journal
migration is internal daemon state. No API wire shape, thin IPC grant, listener
or `ao_local` security exclusion changes.
