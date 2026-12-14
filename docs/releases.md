# Tagged GitHub releases

`scripts/release.py` and [Tagged releases](../.github/workflows/releases.yml)
build committed source from an existing version tag. The tag must match
`frontend/package.json` in that commit. Builds never create tags, upload,
publish, sign or deploy. A release can contain either component or both.
Each component has a signed JSON asset on that release. A client and its paired
daemon can track different versions.

## First release of nathanw-io/agent-orchestrator

1. Inspect local tags (including inherited upstream history), the fork's remote
   tags, and its releases including drafts. An empty releases list does not make
   a version available.

   ```sh
   git tag --list 'v*' --sort=-version:refname
   git ls-remote --tags https://github.com/nathanw-io/agent-orchestrator.git
   gh release list --repo nathanw-io/agent-orchestrator --limit 100
   ```

2. Choose a fresh SemVer above the relevant history. Check the exact candidate
   against both tag lists. Use `vX.Y.Z` or a prerelease such as `vX.Y.Z-rc.1`,
   without build metadata. Commit the corresponding unprefixed version in
   `frontend/package.json` and the frontend workspace entry in
   `package-lock.json`. Review the release tooling and version together on
   `main`. Never move or recycle an existing tag.
3. Bootstrap the signing key below. Protect `main`, release tags and the
   `release` Actions environment. Restrict approvals to trusted releases of
   reviewed commits. Leave `AO_RELEASE_PUBLISH` unset. Run the offline tests.
4. **Only when authorized to release**, have the maintainer tag that reviewed
   commit and push just the chosen tag to the fork. Inspect the build-only
   artifacts and smoke results. Verify native launches on their respective
   platforms. Choose one publisher for this tag, either local or Actions.
5. Sign and publish the exact intended set. Check the published channel and
   download and verify the signed assets independently before enabling any
   installer. Corrections or additional platforms require a fresh version.
   Publishing never starts a deployment.

## Signing and trust

Use a dedicated RSA key of at least 3072 bits. For example, on a secure signing
host in a private directory outside the checkout and artifact directory, with
shell tracing disabled, generate once and record the public fingerprint.

```sh
umask 077
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out release.key
openssl pkey -in release.key -pubout -out release.pub
openssl pkey -pubin -in release.pub -outform DER | openssl dgst -sha256
```

Protect the unencrypted PKCS#8 PEM as a secret. Never put it in Git, command
arguments, workflow inputs, logs, artifacts, caches or builder environments.
Signing and signed verification use Node.js 24 built-ins and Python 3.12+.
For Actions publication, configure the protected `release` environment with
secret `AO_RELEASE_SIGNING_KEY` (private PEM) and variable
`AO_RELEASE_PUBLIC_KEY` (SPKI public PEM). Only the signing step receives
the secret. The upload and finalization steps need only the public key and
the publisher job's GitHub token.

Deliver the public key with reviewed installers, client, daemon and ASB via
a trusted distribution path. Check its SHA-256 SPKI fingerprint independently
before pinning. Never trust a key supplied by the release under verification.
The repository includes **only a test public key**. For planned rotation, ship
the next public key alongside the old one in consumers authenticated with the
old key. After rollout switch the signer and publisher public key together.
During overlap try only locally pinned keys. Retire the old key through trusted
consumer updates, defining which historical pins remain allowed. On compromise
stop signing, revoke the key and rebootstrap trust independently.

## Build locally

Use Git, Python 3.12+, Docker with Buildx and a Linux engine. Native client
builds additionally require Node.js 24 and npm. Windows uses Docker Desktop
with Linux containers. No ASB connection is needed. Set `TAG` to the existing
tag and use a dedicated output directory. On Windows use `py -3`.

```sh
DIR="$HOME/.ao/release-builds/$TAG"
python3 scripts/release.py build --tag "$TAG" --directory "$DIR"
```

| Target | Local builder |
| --- | --- |
| `daemon-linux-x64` | Linux x64 Docker, including emulation on ARM |
| `client-linux-x64` | Same, or `--linux-client-builder native` on Linux x64 |
| `client-windows-x64` | Windows x64 |
| `client-macos-arm64` | Apple Silicon macOS |
| `client-macos-x64` | Intel macOS |

Default builds include the native client plus Linux client and daemon, without
duplicates. Use repeated `--target` flags or `--targets` with a comma-separated
subset. Use `--targets all` for the combined five-target set. Building all five
requires multiple hosts or Actions. Example for just the daemon on Windows

```powershell
py -3 scripts/release.py build --tag $Tag --directory "$HOME/.ao/release-builds/$Tag" --target daemon-linux-x64
```

Each target produces an archive, adjacent `.sha256` and `.manifest.json`.
The manifest records tag, version, full commit, source date, target, migration
tree marker, size and checksum. Builds use fresh Git exports and refuse to
overwrite prior outputs. Completed targets survive later build failures.
Gather only matching tag and commit outputs from all builders before signing.

Clients use Forge, typechecking, thin-client tests and the packaged capability
audit. Keep the launchers, sandbox preparation and whole application together.
Both ASB and bare Linux use the **same** resources-only daemon tarball. It
preserves runtime modes and links, `resources/asb-bundle.json`, embedded
`BUILD_INFO.json`, and the installer and updater in `resources/install`.
The signed archive digest covers all bundled files including any future
update helpers. Ship helpers inside the matching archive and verify before
extraction. Feed v1 never directs consumers to download or execute separate
helper URLs.

## Verify, sign and publish locally

Set `TARGETS` to the exact subset (for example
`daemon-linux-x64,client-linux-x64`) or `all`, and `KEYDIR` to the signing
directory. Check the unsigned build outputs first. For a daemon release,
smoke on Linux x64 with scratch state to check Node, patched ACP, tmux and
fresh readiness. Use Actions or a Linux guest when building on Windows.

```sh
python3 scripts/release.py verify --tag "$TAG" --targets "$TARGETS" --directory "$DIR"
python3 scripts/asb-container/smoke.py "$DIR/ao-daemon-$TAG-linux-x64.tar.gz"
```

Sign once, optionally adding `--notes-file PATH` to bind UTF-8 Markdown to
both feeds. Without a file the signer provides component and version-specific
installation notes. The following shell assignment is scoped to signing.

```sh
AO_RELEASE_SIGNING_KEY="$(cat "$KEYDIR/release.key")" python3 scripts/release.py sign \
  --tag "$TAG" --targets "$TARGETS" --directory "$DIR" --public-key "$KEYDIR/release.pub"
python3 scripts/release.py verify --tag "$TAG" --targets "$TARGETS" --directory "$DIR" --public-key "$KEYDIR/release.pub"
```

Unsigned verification rejects feed files. Signed verification requires the
complete dedicated directory, including every expected feed and signature.
It works offline without a checkout of the tag. Check individual downloads
using the consumer procedure below.

For an authorized publication authenticate `gh` on the publishing host with
release write access. Upload to a draft, inspect it, then finalize separately.

```sh
python3 scripts/release.py upload --repo nathanw-io/agent-orchestrator --tag "$TAG" \
  --targets "$TARGETS" --directory "$DIR" --public-key "$KEYDIR/release.pub"
python3 scripts/release.py publish --repo nathanw-io/agent-orchestrator --tag "$TAG" \
  --targets "$TARGETS" --directory "$DIR" --public-key "$KEYDIR/release.pub"
```

Both commands recheck signatures, tagged source and remote commit. Matching
uploads can resume. Conflicts and published releases are never overwritten.
Finalization requires the exact local and draft asset names, completed uploads,
matching GitHub SHA-256 digests for **every file** and correct prerelease status.
A full release has 15 build files plus four feed files. A daemon-only release
has five files. Do not edit a draft concurrently.

## GitHub Actions

Tag pushes build all five targets. Manual dispatch from `main` accepts an
existing tag and `targets` (default `all`). The validated selection drives
both the build matrix and exact publication checks. Only selected runners
start. The daemon build includes smoke verification. Default runs save
unsigned build artifacts only. No key or write permission is needed.

Explicit `publish=true` on dispatch or the repository variable
`AO_RELEASE_PUBLISH=true` on tag push enables publication. The publisher
waits for all selected jobs and uses trusted tooling from `main`. Only it has
`contents: write`. Leave tag publication disabled when using local builds or
publishing subsets. A later run cannot expand a published release.

## Component feed v1

Each published tag has `ao-client.json` and `ao-client.json.sig` if it includes
any clients, and `ao-daemon.json` and `ao-daemon.json.sig` if it includes the
daemon. There is no mutable global index. See the signed
[client](../test/release-feed/desktop.json) and
[daemon](../test/release-feed/daemon.json) examples.

The detached signature is standard padded Base64 of RSASSA-PKCS1-v1_5 with
SHA-256 over the **exact UTF-8 JSON bytes**, including the final LF, no BOM.
Trim surrounding whitespace on the signature only. Never parse and reserialize
before verification. For example, with a pinned key on a Unix host

```sh
openssl base64 -d -A -in ao-client.json.sig -out signature.bin
openssl dgst -sha256 -verify release.pub -signature signature.bin ao-client.json
```

PowerShell can use .NET RSA `ImportFromPem` and `VerifyData` with SHA256 and
Pkcs1, Electron can use Node `crypto.verify`, and Go can use
`x509.ParsePKIXPublicKey` and `rsa.VerifyPKCS1v15`.

### Deterministic resolution

1. On the consuming host, paginate GitHub releases and assets for exactly
   `nathanw-io/agent-orchestrator`. Ignore drafts and unrelated tags. For a
   private repository use that host's read credentials, for example
   `gh release download "$TAG" --repo nathanw-io/agent-orchestrator --pattern 'ao-client.json*'`.
   ASB downloads and verifies on its host before passing the bundle to the
   guest. Never forward tokens to a guest, renderer, paired host, redirect
   destination or archive. Public GitHub assets may use anonymous HTTPS.
   Treat authentication and transport failures as errors.
2. Default `stable` considers only stable tags, `prerelease` only prereleases.
   Exact `vX.Y.Z[-suffix]` pins allow only that tag, with no fallback. Require
   GitHub prerelease status to agree with the tag. Skip a release that omits
   the whole component. A partial feed/signature pair or advertised component
   assets without their feed are errors.
3. Verify the signature first. Require `formatVersion: 1`, exact publisher,
   component, tag, unprefixed version, matching channel, lowercase 40-hex
   `sourceCommit`, nonempty `releaseNotes` and inclusive `apiCompatibility`
   bounds. Both peers currently require identity API version 1. Check the
   intended peer before switching. Daemons also require `schemaCompatibility`
   equal to `ao-sqlite-` plus the Git migration tree ID. Only matching markers
   permit automatic storage rollback.
4. Require unique supported `target` identifiers for that component, exact
   archive names (`ao-COMPONENT-TAG-OS-ARCH`, Linux `.tar.gz`, others `.zip`),
   positive byte `size` and lowercase 64-hex `sha256`. Skip valid releases
   omitting the requested platform. Choose the highest matching SemVer,
   comparing numeric identifiers numerically, independent of release dates,
   list order and GitHub's latest flag. Reject ambiguity and downgrades even
   for pins. Equal versions are a no-op. Never automatically switch a pinned
   development build.
5. Require the selected feed, signature and every listed archive and sidecar
   in that release. Fail closed on missing or invalid assets without falling
   back. Download only the selected archive and its sidecars. Check the signed
   size and SHA-256 **before extraction**. Compare manifest, checksum sidecar,
   embedded identity and daemon runtime provenance to the signed metadata.
   Never combine components from different commits under one tag. Treat
   notes as data. A checksum alone cannot authenticate a release.

See [installation](release-install.md) for launchers and host requirements.
Feed signing does not provide OS code signing or notarization. Linux daemons
require glibc 2.36 or later. Provider CLIs are installed separately.

### Offline contract tests

```sh
python3 -m unittest discover -s scripts -p 'test_release*.py'
npm --prefix frontend test -- release-workflows.test.ts
```

[Shared vectors](../test/release-feed/cases.json) need no credentials, Git
tags or real binaries. For each case read `feeds` by stem from the same
directory, use `catalog.json` for GitHub tags and asset inventories, and
verify the raw `.json` against `.json.sig` with `public.pem`. Apply any
`signatureFrom` substitution and `remove` inventory omission. Resolve
`policy` and `target` with optional `installed`. Decode the case or default
`archiveBase64` as synthetic download bytes and use `manifestCommit` when
present to simulate mismatched provenance. Expect the specified tag or
reject for the indicated reason. The test key must never enter production
trust stores.
