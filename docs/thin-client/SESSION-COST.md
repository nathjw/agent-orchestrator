# Claude Code Chat session cost

Status: implementation in progress. Scope: general sessions, project tasks and
orchestrators in Chat, initially Claude Code only. Terminal status lines stay as
configured. No desktop pricing credentials, script execution or pricing network
access is added.

The existing ACP path already persists Claude's USD result estimate. The owner's
`agent-sandbox-config/agents/octopus/config/status_line_pricing.py` supplies proxy
pricing, transcript/subagent accounting, cache tiers, subscription separation and
coverage warnings. Reuse that module on the daemon host rather than copying its
rates or parsing the ANSI status-line output.

Add an optional agent cost-read port and a read-only session API. The daemon
resolves the current native identity, account/config home, transcript and launch
environment. A bounded Python bridge imports the known module beside Claude's
configured status line; it never executes `statusLine.command` or a repository
script. Its caches live privately under AO data. Missing helpers/rates and partial
coverage remain explicit. Claude's own estimate is the fallback when the helper
defers. No pricing collector, external price catalogue or telemetry is enabled.

The shared Chat composer displays the host-scoped result beside context usage,
labels estimates, separates subscription value and explains incomplete coverage.
Unsupported harnesses do not request or display this feature. Tests must cover
proxy/native fallback, subscription and unknown/partial pricing, source identity,
timeouts, remote ownership, all Chat roles and retained Terminal behavior.

Record implementing commits, test evidence, exact build/deployment provenance and
maintenance limits here and in the change ledger when complete.
