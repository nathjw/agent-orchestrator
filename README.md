<p align="center">
  <img src="frontend/assets/icon.png" alt="" width="88" height="88">
</p>

# Agent Orchestrator

Manage coding agents on your Linux and macOS hosts from one desktop. Agents keep working when you close the app.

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

**macOS Apple Silicon or Intel** · [Install from a CI artifact or a published release](docs/macos-daemon.md).
The default LaunchAgent starts at login. Follow the pairing steps below.

**Linux x64** · Git, Bash, curl, Python 3.12+, glibc 2.36+, systemd user session

The host can be your desktop. Install as your regular user. Agents inherit your permissions.
Keep upstream data separate. [Already installed?](docs/operations.md#connect-the-client)

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public)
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
