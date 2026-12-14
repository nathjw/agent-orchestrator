# Release the client and daemon

## From GitHub

1. Open [Tag and release client and daemon](https://github.com/nathanw-io/agent-orchestrator/actions/workflows/releases.yml) and click **Run workflow**.
2. Select `main` or a branch containing this workflow. Enter an unused version tag.
   Use `v0.16.0` for a stable release or `v0.16.0-rc.1` to test a branch without updating stable users.
   **The tag determines the channel, even on a branch.**
3. Click **Run workflow**. It creates the tag at the selected commit and continues
   automatically to **Build and test** for each platform, then **Publish GitHub release**.

## From Git

Alternatively, tag the commit you want to ship and push only that tag.

```sh
git tag v0.16.0 HEAD
git push origin refs/tags/v0.16.0
```

A `v*` tag push starts the same workflow. It validates the version and builds
Windows x64, Linux x64, macOS Intel and Apple Silicon clients and one Linux x64
daemon for both bare hosts and ASB. The tag sets the version in the build export.
Ordinary branch pushes and pull requests do not run Actions.

## What gets published

Each platform uploads its tested files directly to a draft, avoiding duplicate
storage in Actions. Once all five jobs pass, the publisher verifies the archives
against the tag, adds the installer feeds, checks GitHub asset digests and publishes the
[release](https://github.com/nathanw-io/agent-orchestrator/releases).
Each archive has a SHA-256 file and build manifest. `ao-client.json` and
`ao-daemon.json` list the exact files, sizes, hashes and compatibility for updaters.
Downloads rely on GitHub repository access and HTTPS. Checksums detect corruption.

For a transient failure use **Re-run failed jobs** on the original run.
For changed code or conflicting assets, use a new tag. Never move an existing tag.

## Local build only

With Git, Python 3.12+, Docker Buildx and an existing tag, build the Linux
daemon without publishing. For a native client install Node 24 and npm too.

```sh
python3 scripts/release.py build --tag v0.16.0 --target daemon-linux-x64 --directory ./out
python3 scripts/release.py verify --tag v0.16.0 --target daemon-linux-x64 --directory ./out
```
