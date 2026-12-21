<p align="center">
  <img src="frontend/assets/icon.png" alt="" width="88" height="88">
</p>

# Agent Orchestrator

Manage coding agents on your Windows, Linux, and macOS hosts from one desktop. Agents keep working when you close the app.

**Independent hard fork of [Orchestrator.inc](https://github.com/OrchestratorInc/agent-orchestrator)**. Unaffiliated with upstream. Credit to the original team and contributors.

- Run parallel tasks in separate Git worktrees.
- Guide agents in chat or a terminal.
- Queue tasks and limit spending.
- Track pull requests through review and merge.

## 1. Install the desktop

**Windows x64** · PowerShell 7.4+

```powershell
$installer = Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-client.ps1'
& ([scriptblock]::Create($installer)) public
```

**Linux x64 or macOS** · Bash, curl, Python 3.12+

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-client.sh | bash -s -- public)
```

## 2. Install the daemon

Run the command for your host as your regular user. It downloads and starts the latest
compatible stable daemon. No repository checkout is needed. The host can be your
desktop. Agents inherit your permissions. Keep upstream data separate.
[Already installed?](docs/release-install.md)

**Windows x64** · PowerShell 7+ and [Git for Windows](https://gitforwindows.org/)

Run this in PowerShell. The daemon starts again at [sign-in](docs/windows-daemon.md).

```powershell
& ([scriptblock]::Create((Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.ps1'))) public
```

Enable pairing on loopback in the same PowerShell window.

```powershell
& "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only
```

**macOS (Apple Silicon or Intel) and Linux (x64 or ARM64)** · Git, Bash, curl, Python 3.12+

On macOS, use a logged-in desktop session for the [LaunchAgent](docs/macos-daemon.md).
Linux requires glibc 2.36+ and a systemd user session.

**Agent Sandbox VM** — In Agent Sandbox Desktop choose **Launch harness**,
then **Launch** beside **orchestrator**. Select **Open in Agent Orchestrator
Desktop** to pair and select the sandbox automatically. Keep the tunnel open
while you work. You can skip the daemon install and manual pairing steps below.
With the CLI, run `asb harness orchestrator` on the host and pair manually.
On Apple silicon the guest uses the Linux ARM64 daemon.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public)
```

Enable pairing on loopback in the same terminal.

```sh
~/.ao/local-host/ao remote-host enable --loopback-only
```

Keep the printed address and one-time pairing code.

## 3. Pair and start a task

**Same computer** — Use the printed address in the app.

**Different computers** — On the desktop, replace `user@host` with your host login and the **last** `3011` with the printed port. Leave this running.

```sh
ssh -N -L 3011:127.0.0.1:3011 user@host
```

For SSH, use the **first** port in the app (`http://127.0.0.1:3011` here).

1. Open **Agent Orchestrator → Add remote host**. Enter a name, the address and the code. Click **Add host**.
2. Host **⋮ → Host settings → Harnesses → Show all harnesses**. Install and sign in to [an agent](docs/harnesses.md).
3. **Add project** → clone a repo or open a folder on the host.
4. **New task** → choose your agent and ask “How do I run the tests?”

---

[Tasks and reviews](docs/workflows.md) · [Install options and updates](docs/release-install.md) · [Host setup](docs/operations.md) · [Development](docs/development.md)

[Issues](https://github.com/nathjw/agent-orchestrator/issues/new/choose) (public PRs closed) · [Report security issues privately](SECURITY.md) · [Apache 2.0](LICENSE) · [Acknowledgements](ACKNOWLEDGEMENTS.md)
