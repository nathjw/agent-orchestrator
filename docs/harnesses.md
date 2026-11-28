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

Install and authenticate harnesses on the daemon host. The desktop shows host readiness and models; it does not install or authenticate local executables. Runtime pins and adapter patches live in `frontend/acp-runtime` and its build scripts.

Support for spawning a harness does not imply every interface transition, reviewer role, model option, or native handoff is supported. Use registry capabilities and daemon-returned model/effort metadata. Do not add guessed transitions or preserve retired harness IDs for historical display.

Keep provider session identity and durable bindings for supported harnesses where needed for resume, cost accounting and handoff. Removing retired harness data must not destroy active supported sessions or their artifacts.
