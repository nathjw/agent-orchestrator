# Consistent context and timeline inspection

Owner goal, 2026-11-26. Follow-up to INSPECTION-AND-CONTROL.md. This goal explicitly
includes Codex alongside Claude Code, OpenCode 2 and dsh, and supersedes the
previous thinking omission for these inspection views.

## Intended behavior

- Closing/navigating away from an inspector follows actual router and thin-panel
  changes, including sidebar settings, board and agent tabs; no stale overlay.
- Use common semantic types: system/developer instructions, tool definition,
  user request, assistant response, thinking, tool call, tool result, compaction
  and model request. Preserve native role/type separately in raw JSON. A provider
  using a user envelope for tool results must not make them user requests.
- Context defaults to formatted native JSON, with a text view that separates
  blocks/paragraphs and puts tool input before its result. Timeline defaults to
  the parsed view and offers raw JSON for every recorded item. Both use type
  icons/labels; main/task-agent menus expose Context and Timeline with icons.
- Keep request/turn/tool hierarchy. Include recorded system/tool request context
  and thinking in timeline details/rows. Native readers must retain request
  ownership and timestamps; unknown timestamps/fields are labelled, not invented.
- Improve all four native readers and inspect the owner's default-69 example
  task read-only. Prefer harness-owned persistence/export contracts. Where a
  provider does not persist exact request/system/tool input, investigate supported
  observation hooks for future capture and label historic coverage accurately.
- Token allocation uses measured provider facts. Show consistent coverage and
  measured totals for all harnesses; do not turn text byte counts into fabricated
  token categories or imply missing definitions are zero tokens.

## Boundaries and validation

All native input is resolved on the owning daemon, bounded and read-only. Raw
means the recorded JSON (native or explicitly labelled AO event), not a fabricated
provider request. Never include process environments or authentication headers.
Plaintext thinking is included as requested; opaque encrypted reasoning cannot
be decoded. Raw/parsed reads cannot start/resume an agent or send a model prompt.
No new listener, desktop execution, Cloud, telemetry or browser automation.

Keep changes additive at domain inspection types, nativeinspection helpers,
provider readers, sessioninsights service and thin inspector/menu seams. Regenerate
API artifacts for changed response shapes. Test classification, raw fidelity,
thinking, call/result correlation, bounds, identities and navigation; run affected
suites/typecheck plus isolated native Electron review. Build/audit the desktop,
build/deploy the required daemon after backup/idle checks, and record implementing
commits and precise coverage in the ledger. Preserve the owner's example sessions.
