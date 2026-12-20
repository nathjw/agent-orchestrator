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

## Stop, update or remove

Windows releases are pinned. Finish work, save changes and stop the daemon.

```powershell
& "$HOME\.ao\local-host\ao.cmd" stop
```

Back up the entire `$HOME\.ao\local-host` directory privately while stopped.
Repeat the install command with `-Update` appended. Choose a newer release.
The installer keeps the original startup mode, data and pairing. Start foreground
installs manually. Check readiness and reconnect. For startup errors check
`startup.log` and `data\daemon.log` under the installation directory.
After a failed schema migration, restore
the matching backup while stopped before running an older release.

To disable sign-in startup use **Settings → Apps → Startup**. To remove
the login entry after stopping the daemon, run

```powershell
Remove-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name AgentOrchestratorDaemon
```

Keep the installation directory until you have saved all work and backed up
your data.
