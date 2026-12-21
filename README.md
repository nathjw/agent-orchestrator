# Agent Orchestrator

Manage coding agents across Windows, macOS and Linux from one desktop. Let Claude Code fix a bug while Codex plans a feature. Both keep working when you close the app.

[Get started](#1-install-the-desktop) · [Supported agents](docs/harnesses.md) · [Updates](docs/release-install.md)

![Trailhead project board showing agents at work, CI checks, pull requests awaiting review and a change ready to merge](docs/images/project-board.png)

- **Work on the same repository in parallel.** Each task gets its own Git worktree.
- **Guide agents** in chat or a terminal as they work.
- **Queue tasks** with dependencies and [spending limits](docs/workflows.md#limit-spending).
- **Track pull requests** through CI, agent review and optional [auto-merge](docs/workflows.md#review-and-merge).

## 1. Install the desktop

Install the app on your computer. The **daemon** runs your agents on the same computer or a remote host. Both installers download the latest compatible stable release.

<details>
<summary><strong>Windows x64</strong> · PowerShell 7.4+</summary>

```powershell
$installer = Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-client.ps1'
& ([scriptblock]::Create($installer)) public
```

</details>

<details>
<summary><strong>macOS (Apple Silicon or Intel) or Linux x64</strong> · Bash, curl, Python 3.12+</summary>

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-client.sh | bash -s -- public)
```

</details>

## 2. Install the daemon

On the host where your code lives, install the daemon and enable pairing as your regular user. Agents inherit your permissions. If you also use the upstream app, keep its data separate.

<details>
<summary><strong>Windows x64</strong> · PowerShell 7+ and Git for Windows</summary>

[Git for Windows](https://gitforwindows.org/) must be on your PATH. The daemon starts now and at [sign-in](docs/windows-daemon.md).

```powershell
& ([scriptblock]::Create((Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.ps1'))) public
```

```powershell
& "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only
```

</details>

<details>
<summary><strong>macOS or Linux</strong> · Git, Bash, curl, Python 3.12+</summary>

- [macOS](docs/macos-daemon.md) (Apple Silicon or Intel) requires a logged-in desktop session.
- [Linux](docs/operations.md) (x64 or ARM64) requires glibc 2.36+ and a systemd user session.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public)
```

```sh
~/.ao/local-host/ao remote-host enable --loopback-only
```

</details>

<details>
<summary><strong>Agent Sandbox VM</strong> · Automatic setup</summary>

In Agent Sandbox Desktop, choose **Launch harness** → **Launch** beside **orchestrator** → **Open in Agent Orchestrator Desktop**. Keep the tunnel open and skip to [your first task](#start-your-first-task).

From the CLI, run `asb harness orchestrator` on the host and pair manually.

</details>

## 3. Pair and start a task

On the **same computer**, use the address printed by the pairing command.

<details>
<summary><strong>Different computers</strong> · Connect over SSH</summary>

On the desktop, replace `user@host` with your SSH login and the **last** `3011` with the printed port. Leave the tunnel running.

```sh
ssh -N -L 3011:127.0.0.1:3011 user@host
```

Use the **first** port in the app (`http://127.0.0.1:3011` here).

</details>

In Agent Orchestrator, select **Add remote host**. Enter a name, the address and the one-time code, then select **Add host**. The code expires in ten minutes.

### Start your first task

1. Open the host’s **⋮ → Host settings → Harnesses → Show all harnesses**. Choose [an agent](docs/harnesses.md), then install and sign in under **Account**.
2. Select **Add project** to clone a repository or open a folder on the host.
3. On the board, select **+ Task**, choose your agent and set **Task type** to **Planning**. Try asking “How do I run the tests in this project? List the commands without changing any files.”

![New task with Planning selected and a question about running the project’s tests](docs/images/first-task.png)

Follow up in chat. For tasks that change code, choose **Implementation**.

[Tasks and reviews](docs/workflows.md) · [Install options and updates](docs/release-install.md) · [Development](docs/development.md) · [Issues](https://github.com/nathjw/agent-orchestrator/issues/new/choose) (public PRs closed) · [Report a security issue privately](SECURITY.md)

---

Agent Orchestrator is an independent hard fork of [Orchestrator.inc](https://github.com/OrchestratorInc/agent-orchestrator), unaffiliated with upstream. Thanks to the original team and contributors. [Acknowledgements](ACKNOWLEDGEMENTS.md) · [Apache 2.0](LICENSE)
