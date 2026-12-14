# Acknowledgements

Agent Orchestrator is an independently maintained hard fork of
[Orchestrator.inc](https://github.com/OrchestratorInc/agent-orchestrator).
We started from [v0.15.3](https://github.com/OrchestratorInc/agent-orchestrator/tree/dec37bc9941e78cf1ebf1ada9e8028b1a2978555).

**Copyright 2026 Untrivial**. The upstream team and its contributors created
the core of this application. Their work includes the Electron workspace,
Go daemon, agent integrations, chat and terminal interfaces, Git worktree
management, session tracking and pull request automation. The original app
icon features [Ruto, the upstream project's brand mark](https://github.com/OrchestratorInc/agent-orchestrator/blob/dec37bc9941e78cf1ebf1ada9e8028b1a2978555/assets/brand/README.md).

This fork changed the desktop into a client for independently installed Linux
daemons. It removed cloud accounts, telemetry and local desktop execution and
added multi-host supervision, shared task agents, work queues, planning and
review workflows, and independent release management.

This project has its own releases and support channels. The upstream project
does not maintain or endorse this fork.

The project is distributed under the [Apache License 2.0](LICENSE).
Third-party software and artwork retain their respective licenses.

## Daemon dependencies

The Linux daemon bundles a modified version of the
[Claude Agent ACP adapter](https://github.com/agentclientprotocol/claude-agent-acp)
and the [Claude Agent SDK for TypeScript](https://github.com/anthropics/claude-agent-sdk-typescript).
The SDK is © Anthropic PBC and is subject to
[Anthropic's terms](https://code.claude.com/docs/en/legal-and-compliance).
Its license is included at `resources/acp-runtime/node_modules/@anthropic-ai/claude-agent-sdk/LICENSE.md`.
To use this integration, install Claude Code separately on the daemon host.

## Desktop dependencies

The desktop archive includes Vite's dependency notices, font licenses and
agent artwork notices under `licenses/`. The diagram renderer includes
[elkjs](https://github.com/kieler/elkjs) under the Eclipse Public License 2.0.
Its [source releases](https://github.com/kieler/elkjs/releases) correspond to
the version recorded in `licenses/renderer-licenses.md`.

Two MIT packages provide their license information in package metadata or
README files. The following MIT terms apply to both.

- [lru_map](https://github.com/rsms/js-lru) — Copyright (c) 2010-2016 Rasmus Andersson <https://rsms.me/>
- [react-remove-scroll-bar](https://github.com/theKashey/react-remove-scroll-bar) — Anton Korzunov

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
