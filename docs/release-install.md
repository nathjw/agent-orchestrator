# Manual installation and updates

For a fresh install, follow the [quick start](https://github.com/nathanw-io/agent-orchestrator#readme).
Use the steps below for a specific version or a manual update.

## Desktop

Quit the client and repeat the quick-start command to install the latest stable version.
For a public fork with public assets, anonymous downloads use these commands instead.

```powershell
& ([scriptblock]::Create((irm 'https://raw.githubusercontent.com/nathanw-io/agent-orchestrator/main/install-client.ps1'))) public
```

```sh
(set -o pipefail && curl -q -fsSL --proto '=https' https://raw.githubusercontent.com/nathanw-io/agent-orchestrator/main/install-client.sh | bash -s -- public)
```

For a preview, download your platform archive and matching `.sha256` from the
[release](https://github.com/nathanw-io/agent-orchestrator/releases). Verify the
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
The shortcut uses `launch` or `launch.cmd` and sets `AO_MANAGED_CLIENT_ROOT`.
Source launchers and manual extracts stay separate.

## Linux x64 daemon

Download a specific daemon archive and checksum into a fresh directory.
Replace the example tag with your chosen version.

```sh
gh release download v0.16.0 --repo nathanw-io/agent-orchestrator --pattern 'ao-daemon-v*-linux-x64.tar.gz*'
sha256sum -c *.sha256
tar -xzf *.tar.gz
python3 resources/install/install-daemon.py --bundle "$PWD"/ao-daemon-*.tar.gz --update
```

Omit `--update` for a new installation. The updater requires the existing
`~/.ao/local-host` systemd user service and a disabled or loopback-only endpoint.
It backs up SQLite, settings and pairing state before switching. A failed update
with a changed schema leaves the service stopped. Restore the matching backup
before downgrading. Configure user lingering if the daemon must survive logout.

Use `--foreground` on a fresh install for an external supervisor. Run
`~/.ao/local-host/ao daemon` under that supervisor and manage updates there.
ASB uses the same archive with its [own deployment path](https://github.com/nathanw-io/agent-orchestrator/blob/main/docs/operations.md).
