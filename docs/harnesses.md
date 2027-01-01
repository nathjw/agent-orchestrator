# Set up an agent

1. Open the paired host’s **⋮ → Host settings → Harnesses**. Select **Show all harnesses** to see uninstalled agents.
2. Choose an agent. Under **Account**, follow the installation and sign-in prompts.
3. Open **New task** and select that agent. Available models, modes and reviewer options vary by host.

| Agent | CLI ID |
| --- | --- |
| Claude Code | `claude-code` |
| Codex | `codex` |
| OpenCode | `opencode-v2` |
| DeepSeek / DSH | `deepseek-harness` |
| Grok Build | `grok` |

If you install the CLI yourself, use the daemon account and keep it on the service’s `PATH`. For OpenCode, check that `opencode --version` reports a 2.x release. Use `opencode-v2` in AO commands and configuration.

## Shared file memories

1. In **Host settings → Session defaults**, set **Memory folder on this host** to an existing absolute path. A project can override it.
2. Check **Use memories** before launch. With a folder configured, new tasks and task agents default to on, reviewers to off. Claude Code uses its own memories.
3. Open **⋮ → Manage memories** on the host or project. Edit the Markdown files, update links in `MEMORY.md` yourself and select **Save**.

Workers get the index at launch and restore. Reviewers with memories enabled receive a fresh read-only index in each review task. Workers use `ao guide memories` before saving a fact. Keep the index under 256 KiB. Shorten it further if OpenCode reports a size error.
In Chat, expand **Read memory** to see the current file. It may have changed since the agent read it.

**Automatic backup** — Use a private Git repository rooted at the memory folder.
Configure Git identity, credentials and an upstream branch on the host.
The daemon commits and pushes Markdown changes at startup and every five minutes, even with the app closed.
Choose **Commit & sync now** to run it immediately. Resolve conflicts or unrelated changes on the host.

## Codex Daybreak

In supported Codex chats, send `/daybreak` alone to toggle it or `/daybreak status` to check it.
The choice applies to future turns in this thread. [Daybreak requirements](https://help.openai.com/en/articles/20001607-using-daybreak-in-codex-cli)

## Grok

Sign in with `grok login` on the host, or save an xAI API key under **Account**.

- **Trust:** Orchestrator records the project's repository in Grok's `trusted_folders.toml` at launch, so its hooks, MCP servers and instructions load without a prompt. A folder you already declined stays declined.
- **Permissions:** Chat offers agent settings, Auto and Bypass. To change them, restart Chat. Terminal also offers Accept edits.
- **Not available:** Grok can't be a reviewer, run scheduled Chat tasks or take over another agent's conversation.

## DeepSeek worker permissions

| Setting | What DSH allows |
| --- | --- |
| Use agent settings | Keeps saved choices, including previous full access. |
| Accept edits | Allows workspace edits, deletes and moves. Asks about other requests. |
| Auto | Starts with workspace access and automatically approves requests, including escalation. |
| Bypass Permissions | Removes filesystem restrictions and approves requests with the host account’s authority. |

Changes apply on the next Chat turn. Reviewers have separate settings and default to read-only Chat.

## Switch from Claude Code to DeepSeek

In idle Claude Code Chat, select DeepSeek and a model. The task, checkout and PRs stay together.

- **Full retained history** (default) sends the active conversation, including tool inputs, outputs and plaintext thinking, to the selected model. Requires DSH 0.2.2-rc.5, session format 4 and enough context. Images, incomplete history or unsupported content can block transfer. Automatic compaction stays off.
- **Summarized handoff** sends a shorter history. Choose it explicitly if full transfer fails.

## Steer or compact DeepSeek Chat

- **Steer** sends text or links during a turn. The agent can finish its current step first. Send images separately.
- Send `/compact` while idle to summarize earlier turns. Strict full-history transfers and reviewers exclude this command.
- After an update, close and resume an idle provider if commands are missing. If recovery fails, preserve the native history and recovery record.

[Tasks and costs](workflows.md) · [Developer checks](development.md#deepseek-integration-checks)
