<p align="center">
  <img src="frontend/assets/icon.png" alt="" width="88" height="88">
</p>

# Agent Orchestrator

Run coding agents on your own Linux hosts and manage them from one desktop.
Give each task a Git worktree, follow progress in chat or a terminal, and track
pull requests through review. Close the desktop and your agents keep working.

**This is an independent hard fork of [Orchestrator.inc](https://github.com/OrchestratorInc/agent-orchestrator)
based on [v0.15.3](https://github.com/OrchestratorInc/agent-orchestrator/tree/dec37bc9941e78cf1ebf1ada9e8028b1a2978555).**
The upstream team and contributors built the core product, including the desktop
workspace, agent integrations, worktree isolation and pull request automation.
This fork is maintained separately and is unaffiliated with upstream.

## TL;DR for upstream users

- **Changed** — The desktop connects to one or more independently managed Linux
  daemons. Repositories, agent CLIs and running sessions stay on those hosts.
  You can run both components on one Linux machine.
- **Removed** — The bundled local daemon, cloud accounts, telemetry, built-in
  browser automation, public tunnel setup and upstream updater.
- **Added** — Agents that collaborate in a shared task checkout, work queues with
  dependencies, planning deliverables, review panels, task budgets and separate
  desktop and daemon updates.

```mermaid
flowchart LR
    desktop["Agent Orchestrator desktop<br/>Windows · macOS · Linux"]
    desktop -->|Pair once per host| first["Linux host A<br/>Daemon · repositories · agents"]
    desktop --> second["Linux host B<br/>Daemon · repositories · agents"]
```

## Get started

You need a **Linux x64 host** and a desktop client. Use a fresh installation
for this fork. Keep any upstream data separate. Agents run with the permissions
of the daemon user, so choose a host and account you trust with your projects.

The commands below install the **[v0.1.0-rc.3 preview](https://github.com/nathanw-io/agent-orchestrator/releases/tag/v0.1.0-rc.3)**.
It supports fresh daemon installs only. Omit the version once a compatible
[stable release](https://github.com/nathanw-io/agent-orchestrator/releases) is available.
Public downloads require no GitHub login. For private access, existing installs
and manual downloads, see the [installation guide](docs/release-install.md).

### 1. Install the desktop

**Windows x64** with PowerShell 7.4+

```powershell
$installer = Invoke-RestMethod 'https://raw.githubusercontent.com/nathanw-io/agent-orchestrator/main/install-client.ps1'
& ([scriptblock]::Create($installer)) public -Version v0.1.0-rc.3
```

**Linux x64 or macOS Intel/Apple Silicon** with Bash, curl and Python 3.12+

```sh
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathanw-io/agent-orchestrator/main/install-client.sh | bash -s -- public --version v0.1.0-rc.3)
```

Open **Agent Orchestrator** from Start, your Linux applications menu or
`~/Applications`. Earlier releases may appear as **Orchestrator**. Windows
and macOS may display a publisher warning.

### 2. Start the daemon

Skip this step if you already have a host. On Linux x64 with Git, glibc 2.36+,
Bash, curl, Python 3.12+ and a systemd user session, run as your regular user.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathanw-io/agent-orchestrator/main/install-daemon.sh | bash -s -- --public --version v0.1.0-rc.3)
```

Install and sign in to a [supported agent CLI](docs/harnesses.md) on this host.
The user service starts automatically. To keep it running after logout, enable
lingering with `loginctl enable-linger "$USER"`. Check the service and enable pairing.

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host enable --loopback-only
```

### 3. Connect and start a task

On the same Linux machine, use the address printed above. From another computer,
forward the authenticated port over SSH and keep the terminal open. Replace
`user@host` and adjust the remote port if needed.

```sh
ssh -N -L 3011:127.0.0.1:3011 user@host
```

In **Remote hosts**, add `http://127.0.0.1:3011` and enter the pairing code.
For a fresh code run `~/.ao/local-host/ao remote-host pair` on the daemon host.
Add a repository on that host, create a task and select the agent you signed in to.

## Learn more

- [Using tasks, queues and reviews](docs/workflows.md) · [Supported agents](docs/harnesses.md)
- [Manual installation and updates](docs/release-install.md) · [Host operations](docs/operations.md)
- [Architecture](docs/architecture.md) · [Security boundaries](docs/security.md) · [Development](docs/development.md)

## Feedback and licensing

[Bug reports and feature requests](https://github.com/nathanw-io/agent-orchestrator/issues/new/choose)
are welcome. We aren't accepting public pull requests at this time. Please
[report security concerns privately](SECURITY.md).

[Apache License 2.0](LICENSE) · [Acknowledgements](ACKNOWLEDGEMENTS.md)
