# Run the daemon on macOS

Use a regular login on an Apple Silicon or Intel Mac. The daemon runs agents,
Git and terminals with that user's permissions. The desktop connects through
the same authenticated host API even on the same Mac.

You need Git, Bash and Python 3.12 or later on your PATH. For downloads you
also need curl or an authenticated GitHub CLI. Check `git --version` and
`python3 --version` in Terminal. With Homebrew you can use `brew install git python`.
Use native Terminal and Python on Apple Silicon. The archive includes the CLI,
Node and the Claude ACP adapter. New terminals use the Mac's native PTY.
Install your preferred provider CLI separately and sign in as the daemon user.

## Install a published release

Run this in Terminal to download and start the latest compatible stable release
without cloning the repository. For a preview, append `--version v1.2.3-rc.1` with the actual tag
after `--public`. Use `--gh` in place of `--public` for authenticated downloads.

```bash
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathjw/agent-orchestrator/main/install-daemon.sh | bash -s -- --public)
```

The installer uses `~/.ao/local-host`. Run without sudo from a logged-in Mac
desktop session. A per-user LaunchAgent starts now and at login. Closing the
desktop app leaves the daemon running. Logout stops it and sleep suspends work.
For a shell-only host, add `--foreground` at installation and start
`~/.ao/local-host/ao daemon` yourself. Keep that terminal open.

## Install from CI before a release

1. Sign into GitHub and open the **PR checks** run for the commit you trust.
2. Under **Artifacts**, download **ao-daemon-macos-arm64** for Apple Silicon
   or **ao-daemon-macos-x64** for Intel. These snapshots expire after 14 days.
3. Unzip the Actions download. In Terminal change to that folder, leaving the
   inner archive, manifest and checksum together. Run

```bash
bash ./install-daemon.sh --bundle ./ao-daemon-*-macos-*.tar.gz
```

Use a separate Mac login for testing a PR against empty data. Treat a
snapshot as executable code from that PR. Checksums detect corruption.
Builds are ad hoc signed and have no Apple notarization.

## Connect and check

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host enable --loopback-only
```

Look for `"state": "ready"` and a loopback address. Enter the printed address
and one-time code in **Add remote host**. Use `~/.ao/local-host/ao remote-host pair`
for another code. From another computer, tunnel the authenticated port with
`ssh -N -L 3011:127.0.0.1:3011 user@mac`, replacing the last port with the
printed port. Connect to `http://127.0.0.1:3011` on the desktop. Keep the primary
API private. Pairing codes expire in ten minutes.

The LaunchAgent uses `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin` and
system paths. It does not source shell profiles. If a provider only works in
your shell, check its path and authentication. For permission errors check
**System Settings → Privacy & Security** and the project folder's permissions.
Check `~/.ao/local-host/launchd.log` and `~/.ao/local-host/data/daemon.log` for
startup errors. For a disabled login item check **General → Login Items & Extensions**.

## Update from the desktop

For a published release running as a LaunchAgent, open **Settings → Remote hosts**
and choose **Check for updates now**. Select **Update when idle** to install the
offered version. **Auto-update when idle** is optional and off by default.
[Update controls and idle checks](operations.md#managing-daemon-updates) also
apply when the desktop runs on another computer.

If an older Mac installation shows **Pinned installation**, update the desktop
and perform the manual upgrade below once using the latest installer and a newer
published release. Foreground daemons and local `--bundle` installs stay pinned.
A verified build can display its version even when pinned.

The daemon uses the installer’s Python and download method (`--public` or `--gh`).
Keep that Python available and the paired listener on loopback. A one-time
LaunchAgent verifies the download, stops the service, backs up the database,
settings and pairing files, then switches releases. It verifies the restarted
process and paired endpoint before the daemon resumes dispatch.

### Recovery

Check `~/.ao/local-host/update-status.json`, `update.log` and `launchd.log` in the
installation directory. If verification fails with the same database schema,
the worker attempts to restore and verify the previous release. After a possible
schema change it stops for recovery. Confirm that the worker has exited and
the daemon is stopped before restoring the recorded previous release and its
matching database, settings and pairing files from the private backup. Keep
the backup private. Only after restoring the original release and state, move
the unresolved status file aside and bootstrap the LaunchAgent below. Check
readiness and reconnect with the existing paired device.

## Stop, update or remove

For a manual update, finish active work and save changes.
Stop a foreground daemon with Control-C or unload the LaunchAgent with

```sh
launchctl bootout "gui/$(id -u)/io.nathanw.ao-host"
```

Verify the daemon has stopped. Back up the entire installation, including data,
credentials and worktrees, in a private location. For example, with enough free space

```sh
ditto "$HOME/.ao/local-host" "$HOME/.ao/local-host-backup-$(date +%Y%m%d-%H%M%S)"
```

Repeat the install command with `--update` appended. Choose a newer version.
The installer preserves foreground or LaunchAgent mode. Start a foreground daemon
again manually. Verify readiness and reconnect. If startup fails after a schema
change, restore the matching backup while stopped before running an older binary.

To start an unloaded LaunchAgent without updating, run

```sh
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/io.nathanw.ao-host.plist"
```

To remove automatic startup, unload the agent and remove only
`~/Library/LaunchAgents/io.nathanw.ao-host.plist`. Retain `~/.ao/local-host`
until you have saved all work and backed up any data you need.
