# Agent Orchestrator

Run the daemon on the Linux machine where your agents work. Install the desktop
client wherever you want to supervise them. Closing the client leaves sessions running.

## Get started

The installers default to the highest compatible stable version. **For a preview such as
`v0.1.0-rc.3`, use [Install a specific version](#install-a-specific-version).**
For this private repo, install [GitHub CLI](https://cli.github.com/) and run
`gh auth login --hostname github.com` on each machine. No source build is needed.

### 1. Install the client

**Windows x64** · PowerShell 7.4+

```powershell
gh api 'repos/nathanw-io/agent-orchestrator/contents/install-client.ps1?ref=main' -H 'Accept: application/vnd.github.raw+json' | Out-String | Invoke-Expression
```

**Linux x64 or macOS Intel/Apple Silicon** · Bash and Python 3.12+

```sh
(set -o pipefail && gh api 'repos/nathanw-io/agent-orchestrator/contents/install-client.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash)
```

Open **Orchestrator** from Start, your Linux applications menu or `~/Applications`.
The desktop checks for stable updates independently of the daemon. Choose
**Later** or **Update and restart**. For private updates, keep GitHub CLI signed
in to github.com with its OS credential store unlocked. To update manually,
quit the app and run the same command again.

### 2. Start the daemon

Skip this step if you already have a host. On Linux x64 with Git, glibc 2.36+,
Python 3.12+ and a systemd user session, run as your regular user in Bash.

```bash
(set -o pipefail && gh api 'repos/nathanw-io/agent-orchestrator/contents/install-daemon.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash)
```

Install and sign in to your [agent CLI](docs/harnesses.md) on this host.
The user service starts automatically. To keep it running after logout, enable
lingering with `loginctl enable-linger "$USER"`. Check the daemon and enable
loopback pairing.

```sh
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host enable --loopback-only
```

### 3. Connect

On the same machine use the address printed above. From another computer,
forward the authenticated port over SSH and keep that terminal open
(replace `user@host` and adjust the remote port if needed).

```sh
ssh -N -L 3011:127.0.0.1:3011 user@host
```

In **Remote hosts**, add `http://127.0.0.1:3011` and enter the pairing code.
For a fresh code run `~/.ao/local-host/ao remote-host pair` on the daemon host.

### Daemon updates

Each managed host checks for releases independently. Its notice names the
host and available version. Choose **Update now** to request installation
when idle, or **Manage** to open **Settings → Remote hosts**. Each host shows
its installed version and its own **Auto-update when idle** switch. This
setting defaults to off and stays on the daemon when you quit the desktop.

The desktop keeps your session open and reconnects to the same paired host.
Wait for the verified running version. For source installs, older daemons,
ASB scheduling or recovery, see [Managing daemon updates](docs/operations.md#managing-daemon-updates).

## Install a specific version

Copy the command for your component and replace `v0.1.0-rc.3` with any
[published tag](https://github.com/nathanw-io/agent-orchestrator/releases).
Quit the client before changing versions. Managed installs refuse downgrades.

**Windows client** · PowerShell 7.4+

```powershell
$installer = gh api 'repos/nathanw-io/agent-orchestrator/contents/install-client.ps1?ref=main' -H 'Accept: application/vnd.github.raw+json' | Out-String
& ([scriptblock]::Create($installer)) -Version v0.1.0-rc.3
```

**Linux or macOS client**

```bash
(set -o pipefail && gh api 'repos/nathanw-io/agent-orchestrator/contents/install-client.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- --version v0.1.0-rc.3)
```

**Linux daemon** · The example preview supports fresh installs only.
For a systemd update, select a tag with the [update helper](docs/release-install.md#linux-x64-daemon) and append `--update`.

```bash
(set -o pipefail && gh api 'repos/nathanw-io/agent-orchestrator/contents/install-daemon.sh?ref=main' -H 'Accept: application/vnd.github.raw+json' | bash -s -- --version v0.1.0-rc.3)
```

The version applies to this install only. Omit it next time to select stable.

## Create a release

Open [Actions → Tag and release client and daemon](https://github.com/nathanw-io/agent-orchestrator/actions/workflows/releases.yml),
choose **Run workflow**, select `main` or your branch and enter a fresh tag
like `v0.16.0` (stable) or `v0.16.0-rc.1` (preview). The workflow tags that commit,
builds and tests all clients and the Linux daemon, then publishes one GitHub release.
Pushing a version tag yourself triggers the same builds. The tag sets the version.
[Release instructions](docs/releases.md) cover both paths.

## More

[Manual installs and daemon updates](docs/release-install.md) · [Source builds and ASB](docs/operations.md) ·
[Development](docs/development.md) · [Architecture](docs/architecture.md) ·
[Security](docs/security.md) · [Workflows](docs/workflows.md) · [MIT license](LICENSE)
