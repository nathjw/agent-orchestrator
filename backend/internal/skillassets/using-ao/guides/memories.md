# Shared memories

Use the configured memory folder and stay within task scope and permissions.
Keep durable facts that will help future work. Skip conversation-only details
and information recorded in repository files or history. If asked to remember
such information, ask what was non-obvious and save that instead.

Check for an existing file first. Update it instead of duplicating it. Remove
incorrect memories and their index entries. Keep one fact per Markdown file.

```markdown
---
name: <short-kebab-case-slug>
description: <one-line summary for recall>
metadata:
  type: user | feedback | project | reference
---

<fact>
```

- **user** records the user's role, expertise or preferences.
- **feedback** records corrections or confirmed approaches and their rationale.
- **project** records goals or constraints. Use absolute dates.
- **reference** points to external resources such as dashboards or tickets.

For feedback and project memories, include **Why:** and **How to apply:** lines.
Link related memories with `[[name]]` using the other memory's slug.

Create `MEMORY.md` if missing. Maintain one line per memory in that index,
for example `- [Title](file.md) — hook`. Keep frontmatter and details in the
individual files. The index loads into future sessions.
