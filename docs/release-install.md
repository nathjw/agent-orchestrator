# Install and update Agent Orchestrator

[First install and pairing](https://github.com/nathjw/agent-orchestrator#readme) · [Releases](https://github.com/nathjw/agent-orchestrator/releases) · [Host guide](https://github.com/nathjw/agent-orchestrator/blob/main/docs/operations.md)

Use matching desktop, daemon and CLI builds. The daemon installer includes the CLI.
The installers pick the latest compatible stable release.

## Update from the app

Save edits and finish uploads first. Select **Check for updates now** in either location.

| Component | Settings | Action |
| --- | --- | --- |
| Desktop | Client updates | **Update and restart** works even without a paired host. |
| Managed Linux, Mac or Windows host | Remote hosts | **Update when idle** waits for work to finish. **Update now** can interrupt agents and lose unsaved work. |

- **Auto-update when idle** applies to future releases on that host, even with the desktop closed.
- After an interrupted desktop update, reopen the same shortcut. Leave installer locks in place.
- For pinned hosts or unmanaged desktops, use the manual options below.

## Choose a version

Quit the app. Edit the [quick start](https://github.com/nathjw/agent-orchestrator#readme) or private commands below.
Replace `TAG` with the full release tag, including `v`.

| Installer | Add |
| --- | --- |
| Windows desktop or daemon | `-Version TAG` after `public` or `gh` |
| Bash, desktop or daemon | `--version TAG` before the final `)` |

Managed desktop installs refuse downgrades. Selecting a preview once keeps future updates on stable.

## Desktop

### Repair the macOS Applications icon

If `~/Applications/Agent Orchestrator.app` shows a generic icon or is missing from Apps,
quit the client and rerun the desktop installer with the original access mode (`public` or `gh`).
Look for `Repaired macOS launcher` even if the installer also reports the version is already installed.
Use `--version TAG` to stay on a specific release.
In-app updates leave the launcher in place.

### Private downloads

Run `gh auth login --hostname github.com` with the OS keyring unlocked.
For reinstalls, match `access` in `~/.ao/client/install.json`. Use these commands for `gh`.

**Windows x64 · PowerShell 7.4+**

```powershell
$installer = gh api 'repos/nathjw/agent-orchestrator/contents/install-client.ps1?ref=main' -H 'Accept: application/vnd.github.raw+json' | Out-String
& ([scriptblock]::Create($installer)) gh
```

**Linux x64 or macOS · Bash**

```bash
(set -o pipefail && gh api 'repos/nathjw/agent-orchestrator/contents/install-client.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- gh)
```

### Manual downloads

Download the [archive and its checksum](https://github.com/nathjw/agent-orchestrator/releases).
Replace `FILE` with the archive’s base name. Verify before extracting the whole package.

| Platform | Verify | Launch after extraction |
| --- | --- | --- |
| Windows x64 | Compare `Get-FileHash FILE.zip` with the `.sha256` file | `run-thin-client.cmd` |
| Linux x64 | `sha256sum -c FILE.tar.gz.sha256` | `./run-thin-client.sh` |
| macOS Intel or Apple Silicon | `shasum -a 256 -c FILE.zip.sha256` | `./run-thin-client.sh` |

Linux needs Electron libraries and user namespaces or a configured Chromium sandbox helper.
Windows and macOS may show publisher warnings.

For a separate preview, set `AO_THIN_DATA_DIR` to an absolute path outside the usual `~/.ao/thin-client`.

## Windows x64 daemon

PowerShell release installs that start at sign-in support updates from a paired
desktop. Older pinned hosts need a [one-time manual update](windows-daemon.md#manual-update).
Foreground and local bundle installs stay pinned.

## macOS daemon

Published LaunchAgent releases support updates from **Remote hosts**. Older
pinned Mac installations need [one manual upgrade](macos-daemon.md#stop-update-or-remove)
to a newer managed release. Foreground and CI installs stay pinned.

## Linux daemon

The installer selects x64 or ARM64 from the Linux machine running it. For an
ASB sandbox, run `asb harness orchestrator` on the host. The guest handles installation
and subsequent updates. An existing x64 sandbox keeps its x64 release feed.

Run as the service user on the host. Updates preserve the existing `ao-host.service` settings.

**Public update**

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public --update)
```

**Private update** · Sign in with GitHub CLI on the host first.

```bash
(set -o pipefail && gh api 'repos/nathjw/agent-orchestrator/contents/install-daemon.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- --gh --update)
```

- **Fresh install** — Omit `--update`. For an external supervisor, replace it with `--foreground` and run `~/.ao/local-host/ao daemon` under that supervisor.
- **Switch from source builds** — Replace `--update` with `--adopt` once. The service must use this installation’s launcher or current daemon and `KillMode=process`.
- **Existing service** — Keep the authenticated endpoint disabled or loopback-only during manual updates. See [host settings](https://github.com/nathjw/agent-orchestrator/blob/main/docs/operations.md#daemon-update-api) to change download access.

### Recovery

Check `~/.ao/local-host/update-status.json` and `journalctl --user -u ao-host.service`.
For sandbox guests, use `/data/.config/harness/orchestrator` as the installation root.

A failed start can roll back automatically if the database is compatible.
**Never run an older binary against a migrated database.**

1. Confirm the updater exited. Stop the service with `systemctl --user stop ao-host.service`.
2. Check `current` and the recorded phase. A full disk can leave stale status. Preserve the failed state.
3. If the release switched and database compatibility changed or is unknown, keep the service stopped.
   - Before restoring, move `ao.db` and any `ao.db-wal` and `ao.db-shm` files together out of `data/` into a private directory.
   - Restore the previous binaries and their matching database, settings and `mobile/` together. Use the recorded backup in `data/private-update-backups/`. Keep it private to the service user.
4. Verify the selected release, database and paired devices. Only then remove any leftover startup guard. For custom units, substitute your service name.

```sh
guard="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/ao-host.service.d/90-ao-update-guard.conf"
if [ -f "$guard" ]; then rm -- "$guard"; fi
systemctl --user daemon-reload
systemctl --user start ao-host.service
~/.ao/local-host/ao status --json
```

Verify the paired connection before moving the unresolved `update-status.json` aside to allow updates.
