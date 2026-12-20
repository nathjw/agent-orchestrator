# Run the daemon on Windows

Use a regular Windows x64 account with [Git for Windows](https://gitforwindows.org/)
and 64-bit Python 3.12 or later on PATH. Open **Git Bash** and check
`git --version`, `curl --version` and `python.exe --version`. Use native Windows
Python. Running the installer inside WSL selects a Linux host.

## Install and start

In Git Bash, install the latest compatible stable release.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public)
```

To select a preview, add `--version v1.2.3-rc.1` with the actual tag before the
final parenthesis. For authenticated downloads use `--gh` instead of `--public`
after signing in with GitHub CLI.

The installer starts the daemon in the background and registers
`AgentOrchestratorDaemon` under the current user's Windows Run key.
Closing the desktop leaves agents running. Signing out stops them and sleep
suspends work. To skip startup registration, add `--foreground` at first
install and run the daemon command below in a separate PowerShell window.

```powershell
& "$HOME\.ao\local-host\ao.cmd" daemon
```

The bundle includes the CLI, Node and the Claude ACP adapter. Terminals use
Windows ConPTY. Install provider CLIs and sign in as the same Windows user.
Restart the daemon after changing the user PATH.

## Try a CI build before release

Download **ao-daemon-windows-x64** from a trusted commit's **PR checks** run
within 14 days. Use a separate Windows login for testing. Extract the Actions
ZIP, keeping the archive, manifest, checksum and script together. Open Git Bash
there and run

```bash
bash ./install-daemon.sh --bundle ./ao-daemon-*-windows-x64.tar.gz
```

The binaries are unsigned. Checksums detect corruption. Only run builds you trust.

## Connect

In PowerShell check for `"state": "ready"`, then enable loopback pairing.

```powershell
& "$HOME\.ao\local-host\ao.cmd" status --json
& "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only
```

Use the address and ten-minute code in **Add remote host**. On a different
computer, [tunnel the authenticated port](../README.md#3-pair-and-start-a-task)
through SSH with OpenSSH Server configured on the host. Keep the primary
API private. For a fresh code, run the second command with `remote-host pair`
in place of `remote-host enable --loopback-only`.

## Stop, update or remove

Windows releases are pinned. Finish work, save changes and stop the daemon.

```powershell
& "$HOME\.ao\local-host\ao.cmd" stop
```

Back up the entire `$HOME\.ao\local-host` directory privately while stopped.
Repeat the Git Bash install command with `--update` before the closing
parenthesis. Choose a newer release. The installer keeps the original startup
mode, data and pairing. Start foreground installs manually. Check readiness
and reconnect. For startup errors check `startup.log` and `data\daemon.log`
under the installation directory. After a failed schema migration, restore
the matching backup while stopped before running an older release.

To disable sign-in startup use **Settings → Apps → Startup**. To remove
the login entry after stopping the daemon, run

```powershell
Remove-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name AgentOrchestratorDaemon
```

Keep the installation directory until you have saved all work and backed up
your data.
