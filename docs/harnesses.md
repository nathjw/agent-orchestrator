# Harnesses

The supported set is defined by `backend/internal/domain/harness.go` and the adapter registries.

| Harness | Canonical ID |
| --- | --- |
| Claude Code | `claude-code` |
| Codex | `codex` |
| OpenCode | `opencode` |
| OpenCode V2 | `opencode-v2` |
| Grok | `grok` |
| Qwen | `qwen` |
| Gemini | `gemini` |
| GitHub Copilot | `copilot` |
| Kimi | `kimi` |
| DeepSeek / DSH | `deepseek-harness` |
| Docker Agent | `docker-agent` |

Install and authenticate harnesses on the daemon host. The desktop shows host readiness and models; it does not install or authenticate local executables. Runtime pins and adapter patches live in `runtime/acp` and its build scripts.

Support for spawning a harness does not imply every interface transition, reviewer role, model option, or native handoff is supported. Use registry capabilities and daemon-returned model/effort metadata. Do not add guessed transitions or preserve retired harness IDs for historical display.

Keep provider session identity and durable bindings for supported harnesses where needed for resume, cost accounting and handoff. Removing retired harness data must not destroy active supported sessions or their artifacts.

DeepSeek reviewers use native ACP Chat, including supporting adversarial reviews.
The default reviewer approval setting keeps DSH's file sandbox read-only and
installs a native pre-execution tool guard before ACP starts. Only file inspection,
fixed Git/GitHub inspection commands and canonical review report/status commands
are admitted. Reports and status are pinned to the worker session; public review
submission retains the canonical publication command. Other tools and arbitrary
shell/network commands are denied even when DSH would not request approval.
The installed DSH must support native tool guards; otherwise reviewer startup
cannot become ready. Only canonical report/status commands can request wider
sandbox access.
Explicit Auto, Accept edits and Bypass settings use the same approval behavior
and workspace sandbox as DeepSeek worker Chat. Model identifiers and effort
values must come from the selected host's DSH catalog. Terminal reviewer launches
are rejected; the worker Terminal bridge does not enforce the reviewer policy.
