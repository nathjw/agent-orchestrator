# Agent Orchestrator

Run the daemon on the Linux machine where your agents work. Install the desktop
client wherever you want to supervise them. Closing the client leaves sessions running.

## Get started

These commands use the [latest stable release](https://github.com/nathanw-io/agent-orchestrator/releases).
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
To update, quit the app and run the same command again.

### 2. Start the daemon

Skip this step if you already have a host. On Linux x64 with Git, glibc 2.36+,
Python 3.12+ and a systemd user session, run as your regular user in Bash.

```bash
(
  set -e
  cd "$(mktemp -d)"
  gh release download --repo nathanw-io/agent-orchestrator --pattern 'ao-daemon-v*-linux-x64.tar.gz*'
  sha256sum -c *.sha256
  tar -xzf *.tar.gz
  python3 resources/install/install-daemon.py --bundle "$PWD"/ao-daemon-*.tar.gz
)
```

Install and sign in to your preferred [agent CLI](docs/harnesses.md) on this host.
The service starts automatically. Check it and enable the authenticated endpoint.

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

## Create a release

Open [Actions → Release client and daemon](https://github.com/nathanw-io/agent-orchestrator/actions/workflows/releases.yml),
choose **Run workflow**, select `main` or your branch and enter a fresh tag
like `v0.16.0` (stable) or `v0.16.0-rc.1` (preview). The workflow tags that commit,
builds all clients and the Linux daemon, verifies them and publishes one GitHub release.
Pushing a version tag yourself triggers the same builds. The tag sets the version.
[Release instructions](docs/releases.md) cover both paths.

## More

[Manual installs and daemon updates](docs/release-install.md) · [Source builds and ASB](docs/operations.md) ·
[Development](docs/development.md) · [Architecture](docs/architecture.md) ·
[Security](docs/security.md) · [Workflows](docs/workflows.md) · [MIT license](LICENSE)
