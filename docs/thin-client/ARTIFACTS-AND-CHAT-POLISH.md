# Artifact discovery and Chat controls

Goal accepted 2026-11-24. Continue the private remote-only variant, preserving
its additive entry points and documented daemon/API ownership.

## Evidence and approach

- Standalone `standalone-7` (Session Artifact) uses DSH Chat with saved Bypass
  permissions. Its workspace sandbox denied a direct write into its separate
  artifact directory; the agent escalated to full access. Scope automatic write
  access to the session's own artifact directory and give an exact short recipe,
  including `__standalone__` links. Preserve approval rules for unrelated paths.
- Add an Artifacts child beneath each project's Orchestrator and beneath the
  host's Sessions section. Read the owning host's APIs; group by lead/session
  and additional agent, retain attribution, and reuse existing artifact viewers
  and actions. Include retained archived history without starting any agent.
- Keep current thinking expansion as the default; add a small composer checkbox
  allowing the reader to keep thinking collapsed without changing model effort.
- For Terminal to Chat, fence input and conclusively stop the owned terminal CLI
  before native history stability checks. Keep durable transition phases,
  identity checks, cancellation boundaries and rollback; never launch competing
  controllers or treat a failed runtime probe as proof of exit.
- General agents: consolidate validation beside the relevant row, avoid duplicate
  summaries, and save the concrete catalog default actually displayed by the
  picker. Preserve saved explicit models, efforts, approval settings and project
  inheritance. Show the lead's active spinner in its tab like additional agents.
- Restore remote `ao render` through an isolated render-only origin. Never put
  the API proxy capability into the page's location, permit general browsing,
  or grant subframes preload/IPC/desktop access. Document any narrow rendering
  exception to the existing frame/request policy and test hostile page behavior.

## Delivery checklist

- [ ] Artifact write permissions and concise standalone/project instructions.
- [ ] Project and standalone artifact navigation, grouping and retained history.
- [ ] Thinking checkbox and active lead tab indicator.
- [ ] Stop Terminal before Chat handoff and test rollback/identity safety.
- [ ] General agent default-model saving and clean validation.
- [ ] Safe remote `ao render` display and instructions.
- [ ] Relevant tests, isolated native desktop and safe local-model ASB checks.
- [ ] Record implementing commits/merge seams, push, rebuild and safe deployment.
