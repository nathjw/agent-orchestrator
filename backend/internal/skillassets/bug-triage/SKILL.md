---
name: bug-triage
description: Clarify human bug reports, check duplicates, and gather separate diagnostic evidence.
---

# Bug triage

Preserve the reporter’s observation, attribution and uncertainty. Ask only missing questions that materially clarify the symptom. A short observation is enough; reproduction and diagnosis are optional. Never invent steps or infer a GitHub identity from a display name.

Draft a specific symptom-based title and concise human report. Keep agent findings in a separate **Agent-collected evidence** section or attachment: command/query, collection time, tested version or commit, relevant result, and limits. Label hypotheses; distinguish the affected installation from a scratch reproduction.

## Evidence

Identify the affected thin client and remote daemon separately, including same-host connections. Record executable/version, configured host and data directory; a port or `dev` version alone does not identify a build. The client never starts a daemon.

Prefer bounded, read-only daemon API/CLI checks and relevant log excerpts. Use `status --json` and `session get <id> --json` only against the identified daemon. If unavailable, record the error; do not start, restart, upgrade or change live state to collect evidence. Consult installed CLI help when needed.

Do not run `doctor` or `agent ls` as routine evidence collectors: they can write files or trigger readiness/authentication checks. Never use `remote-host status --show-password` for diagnostics. Locate the affected process’s logs rather than assuming a default file is current.

Use database queries only when necessary, against the verified path and schema, opened read-only. Select relevant columns and rows. Never attach entire databases, profiles or broad log dumps. Redact credentials, private prompts and unrelated data; inspect the exact artifacts before sharing. Keep diagnostic artifacts under `~/.ao`, outside Git. A failed reproduction does not invalidate the report.

## Duplicates

Search this fork’s open and closed issues and related PRs, using the symptom or exact error:

```bash
gh issue list --repo nathanw-io/agent-orchestrator --state all --search '<symptom or error>' --limit 100
gh pr list --repo nathanw-io/agent-orchestrator --state all --search '<symptom or error>' --limit 100
```

Read likely matches before declaring a duplicate. Record search failures or truncation; empty results do not prove uniqueness. Link a matching issue and draft only the new observation. Explain possible regressions in closed issues.

## Submission

Triage alone does not authorize publishing. Preserve existing authorization and the human body of an existing issue. When publishing is authorized, post collected evidence separately from the human report, use only existing relevant labels, and prefix comments with `:robot: ` exactly once. Do not prefix issue titles, issue bodies or saved reports. Do not retry an ambiguous creation without checking whether it succeeded.

Return the draft or submitted issue link, any duplicate link, and evidence links. Do not automatically implement a fix, push a PR, or spawn a worker.
