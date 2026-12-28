# Install and update Agent Orchestrator

[First install and pairing](https://github.com/nathjw/agent-orchestrator#readme) · [Releases](https://github.com/nathjw/agent-orchestrator/releases) · [Host guide](https://github.com/nathjw/agent-orchestrator/blob/main/docs/operations.md)

Use matching desktop, daemon and CLI builds. The daemon installer includes the CLI.
The installers pick the latest compatible immutable stable release. Earlier mutable releases cannot be selected. Public installs check GitHub’s release digests over HTTPS. Private bootstrap commands verify the signed release attestation with GitHub CLI.

## Android

Download `ao-android-<tag>-universal.apk` from the same immutable release.
[Check its digest and signer, install and pair](https://github.com/nathjw/agent-orchestrator/blob/main/docs/android-release.md).
For updates, open the higher-version APK and choose **Update** to keep pairing.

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
| Bash, desktop or daemon | `--version TAG` after the access option |

Managed desktop installs refuse downgrades. Selecting a preview once keeps future updates on stable.

## Desktop

### Desktop launcher icons

Managed Linux and macOS upgrades refresh the standard launcher artwork.
After an in-app update, the newly activated client checks the launcher again.
Keep your existing pin. Customized shortcuts and artwork stay in place.
On Linux, the application menu and running window use `ao-managed-client.desktop`.
Unmanaged builds use `ao-remote.desktop`.

If `~/Applications/Agent Orchestrator.app` shows a generic icon or is missing from Apps,
quit the client and rerun the desktop installer with the original access mode (`public` or `gh`).
Look for `Repaired macOS launcher` even if the installer also reports the version is already installed.
Use `--version TAG` to stay on a specific release.

### Private downloads

Use a current GitHub CLI with `gh release verify-asset`. Run `gh auth login --hostname github.com` with the OS keyring unlocked.
For reinstalls, match `access` in `~/.ao/client/install.json`. Use these commands for `gh`.

**Windows x64 · PowerShell 7.4+**

```powershell
& {
    $repo = 'github.com/nathjw/agent-orchestrator'
    $file = New-TemporaryFile
    try {
        gh release download -R $repo -p install-client.ps1 -O $file.FullName --clobber
        if ($LASTEXITCODE) { throw 'Installer download failed' }
        gh release verify-asset -R $repo $file.FullName
        if ($LASTEXITCODE) { throw 'Installer verification failed' }
        & ([scriptblock]::Create([IO.File]::ReadAllText($file.FullName))) gh
    } finally { $file.Delete() }
}
```

**Linux x64 or macOS (Apple Silicon) · Bash**

```bash
(set -e
repo=github.com/nathjw/agent-orchestrator
dir=$(mktemp -d)
trap 'rm -rf -- "$dir"' EXIT
gh release download -R "$repo" -p install-client.sh -D "$dir"
gh release verify-asset -R "$repo" "$dir/install-client.sh"
bash "$dir/install-client.sh" gh)
```

### Manual downloads

For signed verification, follow the [release verification instructions](https://github.com/nathjw/agent-orchestrator/blob/main/docs/releases.md#verify-a-public-release).
Download the [archive and its checksum](https://github.com/nathjw/agent-orchestrator/releases).
Replace `FILE` with the archive’s base name. Verify before extracting the whole package.

| Platform | Verify | Launch after extraction |
| --- | --- | --- |
| Windows x64 | Compare `Get-FileHash FILE.zip` with the `.sha256` file | `run-thin-client.cmd` |
| Linux x64 | `sha256sum -c FILE.tar.gz.sha256` | `./run-thin-client.sh` |
| macOS (Apple Silicon) | `shasum -a 256 -c FILE.zip.sha256` | `./run-thin-client.sh` |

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
to a newer managed release. Foreground and local bundle installs stay pinned.

## Linux daemon

The installer selects x64 or ARM64 from the Linux machine running it. For an
ASB sandbox, run `asb harness orchestrator` on the host. The guest handles installation
and subsequent updates. An existing x64 sandbox keeps its x64 release feed.

Run as the service user on the host. Updates preserve the existing `ao-host.service` settings.

**Public update**

```bash
python3 -I -c '
import hashlib, json, os, subprocess, sys
def get(path, accept):
    return subprocess.check_output(["curl", "-q", "-fsSL", "--proto", "=https", "-H", "Accept: "+accept, "https://api.github.com/repos/nathjw/agent-orchestrator/releases/"+path])
r = json.loads(get("latest", "application/vnd.github+json"))
if r.get("immutable") is not True: sys.exit("Expected an immutable GitHub release")
a, = [a for a in r["assets"] if a["name"] == "install-daemon.sh" and a["state"] == "uploaded"]
script = get("assets/"+str(int(a["id"])), "application/octet-stream")
if a["digest"] != "sha256:"+hashlib.sha256(script).hexdigest(): sys.exit("Installer digest mismatch")
os.execl("/bin/bash", "bash", "-c", script, "--", *sys.argv[1:])
' --public --update
```

**Private update** · Sign in with GitHub CLI on the host first.

```bash
(set -e
repo=github.com/nathjw/agent-orchestrator
dir=$(mktemp -d)
trap 'rm -rf -- "$dir"' EXIT
gh release download -R "$repo" -p install-daemon.sh -D "$dir"
gh release verify-asset -R "$repo" "$dir/install-daemon.sh"
bash "$dir/install-daemon.sh" --gh --update)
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
