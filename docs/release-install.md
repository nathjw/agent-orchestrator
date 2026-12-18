# Manual installation and updates

For a fresh install, follow the [quick start](https://github.com/nathjw/agent-orchestrator#readme).
Use the steps below for a specific version or a manual update.

## Updating after the repository move

The installers require release feeds published as `nathjw/agent-orchestrator`.
Wait for a stable release with that publisher before switching an existing install.

- **Managed desktop** — If `~/.ao/client/install.json` names the previous owner,
  quit the app and move `~/.ao/client` and its application shortcut aside.
  Keep `~/.ao/thin-client` in place to preserve your settings and pairings.
  Reinstall using the same access mode, either [public](https://github.com/nathjw/agent-orchestrator#readme)
  or [GitHub CLI](#private-downloads-and-existing-desktop-installs).
- **Managed systemd daemon** — Run the [manual update](#linux-x64-daemon)
  once so future update checks use the new repository.

## Desktop

Open **Settings → Client updates** and select **Check for updates now** to
look for a compatible stable release without a paired daemon. This page
shows the installed and available versions, the last successful check,
the next check or retry, and any GitHub access problem. Use the managed
installer if the desktop reports an unmanaged or unverifiable installation.

The managed desktop checks GitHub at startup and every 30 minutes. Failed
checks back off from one minute to 15 minutes. **Later** silences that
version until a manual check or restart. **Update and restart**
saves drafts, blocks the desktop and installs the highest newer stable release
for this platform and API. Finish pending edits and file uploads first. Queue
drafts need OS encryption and cannot include pending attachments.

### Install a specific version

The [quick start](https://github.com/nathjw/agent-orchestrator#readme)
and private downloads below select the latest compatible stable release.
To choose a [published tag](https://github.com/nathjw/agent-orchestrator/releases),
quit the client and edit the command for your platform. Replace `TAG` with the
full tag, including the leading `v`.

- **PowerShell** — Add `-Version TAG` after `public` or `gh` on the second line.
- **Bash** — Add `--version TAG` after `public` or `gh`, before the closing `)`.

Managed installs refuse downgrades. Choosing a preview once does not
subscribe you to future previews.

### Private downloads and existing desktop installs

The desktop records the installer's download mode. Public installs check for
updates anonymously. Existing GitHub CLI installs keep using the OS keyring.
Run `gh auth login --hostname github.com` on the desktop with the keyring
unlocked. Use a current GitHub CLI in a standard install location or on PATH.

When reinstalling, match the `access` value in `~/.ao/client/install.json`.
For `gh` installs, run the command below for your platform. Existing shortcuts
may keep their earlier name.

```powershell
$installer = gh api 'repos/nathjw/agent-orchestrator/contents/install-client.ps1?ref=main' -H 'Accept: application/vnd.github.raw+json' | Out-String
& ([scriptblock]::Create($installer)) gh
```

```sh
(set -o pipefail && gh api 'repos/nathjw/agent-orchestrator/contents/install-client.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- gh)
```

### Manual downloads

For a separate, unmanaged copy, download your archive and matching `.sha256` from the
[release](https://github.com/nathjw/agent-orchestrator/releases). Verify the
hash before extracting the entire package. Keep the directory together.

| Platform | Verify | Extract and launch |
| --- | --- | --- |
| Windows x64 | `Get-FileHash FILE.zip` | Extract ZIP and run `run-thin-client.cmd` |
| Linux x64 | `sha256sum -c FILE.tar.gz.sha256` | `tar -xzf FILE.tar.gz`, then `./run-thin-client.sh` |
| macOS Intel or Apple Silicon | `shasum -a 256 -c FILE.zip.sha256` | Use Archive Utility, then `./run-thin-client.sh` |

Linux needs Electron desktop libraries and user namespaces or a configured Chromium sandbox helper.
Windows and macOS may show OS trust warnings. State stays in `~/.ao/thin-client`.
Set an absolute `AO_THIN_DATA_DIR` to try a preview separately.

### Managed client layout

`~/.ao/client/install.json` records ownership, platform and access mode.
`versions` contains the active tag then optional previous tag, one per line.
`releases/<tag>` holds the package, `BUILD_INFO.json` and `ao-client.json`.
The shortcut uses `launch` on Linux and macOS and `launch.exe` on Windows.
Both set `AO_MANAGED_CLIENT_ROOT`. Source launchers and manual extracts stay separate.

On Windows, open **Agent Orchestrator** from Start or use
`%USERPROFILE%\.ao\client\launch.exe` for a shortcut that follows updates
without opening a console. If an existing taskbar pin points into `releases`,
unpin it once, open the updated client from Start and pin the running window
again. Earlier releases that lack the GUI launcher use `launch.cmd`.

The client checks the archive size and SHA-256 against the feed and sidecars,
then validates the extracted build before activation. The client writes and
flushes a private journal before acquiring `.activate` with a hard link.
This publishes the complete journal without replacing a manual installer's
lock directory. On filesystems without hard links, use the manual installer.
The previous client monitors the trial launch from a separate Electron profile.
The shortcut keeps starting the working version until the new UI mounts and
restores drafts. Only then does the monitor switch `versions` and let the
new window open. If startup fails, the monitor waits for the trial to exit
before relaunching the working version with **Retry**. The shortcut, pairings
and data directory stay in place. If interrupted, open the same
shortcut again to finish recovery. Leave an active installer lock alone.

## Linux x64 daemon

To update a managed systemd installation to the latest compatible stable
release, run the following on the daemon host for public downloads.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public --update)
```

For private downloads, sign in with GitHub CLI on the host and use this
update command instead.

```bash
(set -o pipefail && gh api 'repos/nathjw/agent-orchestrator/contents/install-daemon.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- --gh --update)
```

For a fresh install, omit `--update` from either command. To select a specific
release, add `--version TAG` before the closing `)`. The `v0.1.0-rc.3` preview
supports fresh installs only.

Use **Settings → Remote hosts → Check for updates now** for a paired daemon.
The daemon checks every 30 minutes and retries failures after 15 minutes.
**Refresh status** reads status only. **Update when idle** stages this release
and waits for idle. **Update now** confirms a restart even during active work
and can take over a waiting request. **Auto-update when idle** applies to future
releases on that host.

New service installations with managed updates remember the download mode.
Updates preserve the existing service configuration. See
[daemon update settings](https://github.com/nathjw/agent-orchestrator/blob/main/docs/operations.md#daemon-update-api)
to change it.

The default selects the highest compatible stable version with an `ao-daemon.json`
feed. Repeating an install of the same release leaves the service alone.
Keep Git and your signed-in agent CLIs on the service's PATH. Python 3.12+,
glibc 2.36+ and a running systemd user manager are required. For unattended
hosts, `loginctl enable-linger "$USER"` keeps that manager running across logouts.

`--update` uses the existing `~/.ao/local-host` and `ao-host.service`. Keep
the authenticated endpoint disabled or loopback-only. A local source deployment
pins the installation to source. To switch it or a legacy service to releases,
replace `--update` with `--adopt` once. The service must already use this
installation's launcher or current daemon and `KillMode=process`. Adoption
keeps the unit, CLI wrapper, data, sessions and paired devices. Earlier previews
without the helper support fresh installation only.

Use `--foreground` on a fresh install for an external supervisor. Run
`~/.ao/local-host/ao daemon` under that supervisor and manage updates there.
Sandbox guests use the [same user service and updater](operations.md#persistent-sandbox-installation) under `/data/.config/harness/orchestrator`. Use that root for recovery.

### Recovery

Check `~/.ao/local-host/update-status.json` and
`journalctl --user -u ao-host.service`. The updater records the previous
release and the backup directory under `data/private-update-backups/`.
The backup contains private data. Keep it accessible only to the service user.

A failed start with matching SQLite compatibility rolls the binaries back.
If compatibility changed or is unknown, leave the service stopped. Keep a
copy of the failed state. Before reverting to the previous release, restore
the matching backup's database, settings and `mobile/` together while stopped.
Move aside any newer `ao.db-wal` and `ao.db-shm` files along with the failed
database. Never run the old binary against a migrated database.

Before stopping the daemon, the updater installs a temporary systemd
`ExecCondition` drop-in. It allows starts while the updater holds its lock.
If the updater exits before verifying the new release or a rollback, the
remaining drop-in blocks startup even after a reboot. The service keeps its
prior enablement. If the disk filled up, the last recorded phase may be stale.

Confirm the updater has exited and stop the service. Inspect `current` and
the recorded phase. If no switch occurred, the previous release is still
selected. Otherwise restore matching data and binaries as above. Check the
paired devices against the backup. **Only after restoring a consistent host**,
remove the guard if present and reload the user manager.

```sh
guard="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/ao-host.service.d/90-ao-update-guard.conf"
if [ -f "$guard" ]; then rm -- "$guard"; fi
systemctl --user daemon-reload
```

For a custom unit, substitute its name for `ao-host.service`. Start the service
with `systemctl --user start ao-host.service` when ready. Check
`~/.ao/local-host/ao status --json` and the paired endpoint. Only then move
the unresolved `update-status.json` aside to allow further updates.
