# Thin-client change ledger

## Agent planning draft management

The daemon now exposes scoped draft read/edit/delete operations. Agents can
refine authorized project drafts without broadening human queue edit APIs or
changing execution settings. Trusted transport identity, live actor/project
gates and transactional revision/draft checks protect human promotion and
admission. Original creation attribution survives; a separate mutation audit
records edit/delete actor and time even after item deletion. A deletion trigger
retires every work item ID, including human deletion before any agent mutation
and deletion after promotion. Creation rejects retired IDs across projects, so
new proposals cannot collide with history or inherit old revision-based calls.

The existing SQLite item triggers emit normal work-queue change events. The
thin client continues refreshing through its current host-qualified event path;
no new polling, agent wakeups, client execution or daemon lifecycle control is
introduced. Attachment pruning stays within the affected item's namespace.
Primary/secondary listener authentication, Origin/CSP and sandbox rules are
unchanged. The new routes require scoped transport identity, not caller headers.
