# Install a GitHub release

Download the matching signed component feed, signature, archive, `.sha256`
and `.manifest.json` from the same nathanw-io/agent-orchestrator release.
Follow the [feed verification procedure](https://github.com/nathanw-io/agent-orchestrator/blob/main/docs/releases.md#component-feed-v1)
using a previously trusted public key. Verify the signed digest and size
before extraction. The checksum commands below are additional integrity checks.
Authenticate private downloads on the consuming host.
No source checkout, Go, npm, or compiler is needed to run the downloaded software.

## Thin client

- **Windows x64:** compare `Get-FileHash .\ao-client-VERSION-windows-x64.zip -Algorithm SHA256`
  with the sidecar, extract the complete ZIP, and run `run-thin-client.cmd` from
  the extracted directory. Keep the whole directory together. This launcher uses
  built-in Windows tools; the optional `.ps1` launcher requires PowerShell 7.4.
- **Linux x64:** run `sha256sum -c ao-client-VERSION-linux-x64.tar.gz.sha256`,
  extract with `tar -xzf`, then run `./run-thin-client.sh` in the extracted directory.
  Electron requires desktop libraries and either permitted user namespaces or an
  existing configured Chromium sandbox helper. The launcher retains sandboxing;
  do not add `--no-sandbox` or change global security policy to launch it.
- **macOS:** select `macos-arm64` for Apple Silicon or `macos-x64` for Intel. Verify
  using `shasum -a 256 -c ARCHIVE.zip.sha256`. Extract with Archive Utility or
  `ditto -x -k ARCHIVE.zip DESTINATION`. Run `run-thin-client.sh`, or move
  `frontend/out/ao-remote-darwin-ARCH/ao-remote.app` into Applications and open it.

Windows/macOS builds are unsigned and may trigger OS trust warnings or blocks.
State defaults to `~/.ao/thin-client`. Launchers support an absolute
`AO_THIN_DATA_DIR` override. Quit the old client before replacing its application
directory; retain your state directory.

The client never starts a daemon. Add the independently managed host in Remote
hosts and pair it. On the same machine use the authenticated loopback secondary
endpoint. For remote access use the host's authenticated endpoint or an SSH tunnel
to it; do not expose the unauthenticated primary API.

## Linux x64 daemon

The complete bundle includes the `ao` daemon/CLI, Node, ACP adapters and tmux.
It requires a glibc Linux host (Bookworm/glibc 2.36 baseline), Git, and separately
installed/authenticated provider CLIs. Docker is needed only by providers that
use it. Installation tooling requires Python 3.12+. On Debian 12, provide Python
3.12+ separately; the distribution's default Python is older.

After verifying the download, extract in a new directory and run the included
installer, pointing it at the original archive and adjacent checksum:

```sh
sha256sum -c ao-daemon-VERSION-linux-x64.tar.gz.sha256
mkdir daemon-install
tar -xzf ao-daemon-VERSION-linux-x64.tar.gz -C daemon-install
python3 daemon-install/resources/install/install-daemon.py --bundle "$PWD/ao-daemon-VERSION-linux-x64.tar.gz"
```

The default installation is `~/.ao/local-host`, with versioned releases, a
`current` link, a persistent `data` directory and an `ao` wrapper. The installer
refuses an existing destination/service. It creates and starts the systemd user
service `ao-host.service`, then checks readiness. It needs a working user service
manager; configure user lingering separately if the service must survive logout.

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host enable --loopback-only
~/.ao/local-host/ao remote-host pair
```

Add `~/.ao/local-host` to PATH if you want to invoke `ao` directly. Keep pairing
codes private. The installer does not automatically enable network access.

For a container or an external supervisor, add `--foreground` when installing.
It sets up the same files without contacting systemd; start
`~/.ao/local-host/ao daemon` in your supervisor. `--root` can select a different
new directory beneath `~/.ao`. Agent-sandbox can instead consume the bundle using
its own existing deployment/runtime layout.

## Updating a daemon

Download and verify the new release. Extract its installation tools into a new
directory and run the same command with `--update`. This uses the existing local
updater: it validates the bundle before stopping the service, backs up retained
state, switches the active release, and checks readiness. It preserves provider
processes. Automatic rollback is permitted only for matching schema compatibility;
a schema-changing failure leaves the service stopped with its backup location.

The updater supports existing Linux x64 systemd installations with the expected
layout and a disabled or loopback-only paired endpoint. Foreground/sandbox service
updates remain the external supervisor's responsibility: stop the daemon, back up
its persistent state and respect schema compatibility before activating a bundle.
Never run an older binary against a newer database without restoring matching state.
