# Run the daemon on Windows

Use a regular Windows x64 account with PowerShell 7 or later and
[Git for Windows](https://gitforwindows.org/) on PATH. Check `git --version`
in PowerShell. The installer uses Windows' built-in `tar.exe`. You don't need
Bash, Python or a repository checkout.

## Install and start

Paste this line into PowerShell to install the latest compatible stable release.

```powershell
& ([scriptblock]::Create((Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.ps1'))) public
```

To select a preview, append `-Version v1.2.3-rc.1` with the actual tag.
For authenticated downloads, sign in with GitHub CLI and replace `public` with `gh`.

The installer starts the daemon in the background and registers
`AgentOrchestratorDaemon` under the current user's Windows Run key.
Closing the desktop leaves agents running. Signing out stops them and sleep
suspends work. To skip startup registration, add `-Foreground` at first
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
ZIP, keeping the archive, manifest, checksum and script together. Open PowerShell
in that folder and run

```powershell
.\install-daemon.ps1 -Bundle (Get-Item .\ao-daemon-*-windows-x64.tar.gz).FullName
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

## Update from the desktop

For PowerShell release installs that start at sign-in, open **Settings → Remote
hosts** on the paired desktop. Choose **Check for updates now** and **Update
when idle**. You can cancel a waiting update. **Update now** can interrupt
work and lose unsaved changes.

The daemon checks for newer compatible stable builds every 30 minutes.
**Auto-update when idle** is off by default. Enabling it lets the host update
even when the desktop is closed. Keep `pwsh.exe` and Git on PATH for the
signed-in user. Public downloads use `curl.exe`. For `gh` installations keep
GitHub CLI signed in on the host.

Older pinned installations need one manual update to a release that includes
the Windows updater. Foreground and local `-Bundle` installs stay pinned.
To pin a managed release, set `AO_DAEMON_UPDATE_MODE=pinned` in the daemon's
environment before starting it.

## Manual update

Finish work, save changes and stop the daemon.

```powershell
& "$HOME\.ao\local-host\ao.cmd" stop
```

Back up the entire `$HOME\.ao\local-host` directory privately while stopped.
Run the installer for a newer release. For private downloads replace `public` with `gh`.

```powershell
& ([scriptblock]::Create((Invoke-RestMethod 'https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.ps1'))) public -Update
```

The installer keeps the original startup mode, data and pairing. Start foreground
installs manually. Check readiness and reconnect. For startup errors check
`startup.log` and `data\daemon.log` under the installation directory.

## Recover a failed managed update

Check `$HOME\.ao\local-host\update-status.json` and `data\daemon.log`.
The worker verifies the release again, stops the daemon, backs up the database,
settings and pairing files under `data\private-update-backups`, then switches
`current`. A successful restart verifies the process and paired endpoint.
If startup fails with a compatible schema, the worker attempts to restore the
previous release. A `rolled-back` result means that release is running again.

For `recovery-required` or an interrupted switch, confirm the worker has
exited before intervening. Stop the daemon and preserve the failed installation.
**Never start an older daemon against a migrated database.** Restore the
recorded `previous` directory as `current` together with its complete matching
`backup`. Move the failed database and all its journal, WAL and SHM files
aside together before restoring the database, settings and `mobile` files.
Keep backups private. After restoring the original release and state, move
`update-status.json` aside and start `ao.cmd daemon`. Verify readiness, the
installed version and the original paired device before resuming work.

## Remove

To disable sign-in startup use **Settings → Apps → Startup**. To remove
the login entry after stopping the daemon, run

```powershell
Remove-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name AgentOrchestratorDaemon
```

Keep the installation directory until you have saved all work and backed up
your data.
