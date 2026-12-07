# Agent Orchestrator

A private hard fork for supervising coding agents through a thin Electron client and independently managed Go daemons. A daemon on the desktop's machine is still connected as a remote host. Closing the client leaves daemon sessions running.

The retained product includes Chat and Terminal sessions, task agents, work queues, correlated messaging, checkpoint pauses, PR stacks, multi-agent reviews, and artifacts. It does not use the original desktop, bundled local daemon, Cloud accounts, telemetry, or upstream auto-updates. There is no upstream synchronization workflow.

## Start here

- [Development](docs/development.md): install dependencies, build, test, and regenerate contracts.
- [Operations](docs/operations.md): connect hosts, build bundles, and update an existing daemon service.
- [Releases](docs/releases.md): build tagged downloads locally or in Actions, publish to GitHub, and install without source.
- [Architecture](docs/architecture.md): component ownership and durable state.
- [Security](docs/security.md): authentication, host identity, and execution boundaries.
- [Workflows](docs/workflows.md): tasks, messaging, reviews, pauses, and artifacts.
- [Harnesses](docs/harnesses.md): supported agents and runtime responsibilities.

For code changes, follow [AGENTS.md](AGENTS.md). This repository retains its [MIT license](LICENSE).
