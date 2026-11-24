# Dependency security refresh

Completed 2026-11-24. Preserve the private desktop/`ao_local` security boundaries
while updating the dependencies actually used by those artifacts and their
build/test tools. Inventory every package tree so excluded upstream surfaces are
visible; do not confuse their advisory counts with shipped thin-client code.

## Approach

1. Save baseline npm audits and verify direct versions against npm's current
   registry metadata. Check the private daemon with `govulncheck` and inventory
   its actual module graph. Keep complete local reports outside source control.
2. Upgrade compatible direct dependencies and refresh transitive resolutions.
   Attempt stable major upgrades where practical, retaining compatibility pins
   only with an explicit reason. Do not apply forced audit fixes blindly or
   downgrade existing coordinated terminal prereleases to older stable tags.
3. Validate shared UI, the desktop, private daemon and bundled ACP runtime.
   Keep generated API output compatible; record intentional codegen changes.
   Rebuild and audit the thin package, verify in an isolated native desktop and
   build/scan a private daemon bundle. Do not interrupt the user's active agents
   to deploy a security build.
4. Record final package identities, before/after advisory counts, unresolved
   upstream risks, exact validation gaps and implementing commits here and in
   the change ledger. Push the validated changes to the private fork.

## Baseline

`npm audit` counts include development dependencies and upstream features not
shipped in the thin desktop. Entries count affected package nodes, not unique
CVEs or proof of an exploitable application path.

| Lockfile scope | Critical | High | Moderate | Low |
| --- | ---: | ---: | ---: | ---: |
| Repository tooling | 0 | 2 | 1 | 0 |
| Desktop | 1 | 39 | 9 | 6 |
| Shared product UI | 0 | 3 | 2 | 0 |
| Cloud client | 0 | 5 | 2 | 0 |
| ACP runtime | 1 | 4 | 4 | 0 |
| Developer scripts | 1 | 7 | 1 | 0 |
| Docs website | 1 | 5 | 2 | 1 |
| Mobile | 1 | 9 | 9 | 2 |

Full local baseline reports and verified direct-version metadata are under
`/tmp/ao-security-refresh`. Findings include Electron, renderer/build tooling,
archive/network libraries, and excluded Next.js/mobile/script dependency trees.
The docs website, mobile app, Cloud/Daytona tooling and retired npm distribution
are separate from the private desktop/daemon distribution; the delivered scope
and retained compatibility holds are recorded below.

## Delivered scope and commits

The owner selected **thin desktop, daemon and build tools**. Separate mobile,
docs-site, Cloud client, Daytona scripts, retired npm distribution and external
harness/inference installations are unchanged. Their baseline counts above are
inventory, not a claim that those products were remediated.

- Plan/baseline: `c7bda97386`.
- Dependency refresh and compatibility adjustments: `33e34f9621`.
- Compiler-specific tmux cache and explicit formula fixture: `3cfda93119`.
- Browser-input, async-query and CSSOM test fixtures: `42bc9826e9`.

| In-scope npm lockfile | Baseline affected package entries | Final |
| --- | ---: | ---: |
| Repository tooling | 3 | 0 |
| Desktop, including development dependencies | 55 | 0 |
| Shared product UI | 5 | 0 |
| Bundled ACP runtime | 9 | 0 |

The source scan and the **actual bundled `ao_local` executable** report zero
Go vulnerability findings. The baseline scan reported the two chi package
advisories [GO-2026-5775](https://pkg.go.dev/vuln/GO-2026-5775) and
[GO-2026-5777](https://pkg.go.dev/vuln/GO-2026-5777), with no function-level trace.
Audit counts reflect the databases queried on this date, not an exhaustive
security review or an aggregate count of distinct CVEs.

## Principal upgrades

Versions below are resolved lockfile versions, not just manifest ranges.

| Dependency | Before | After |
| --- | --- | --- |
| Electron | 44.7.0 | 45.4.1 |
| Electron Forge | 7.11.2 | 8.0.1 |
| React / React DOM | 19.2.7 | 19.3.1 |
| DOMPurify | 3.4.17 | 3.5.0 |
| Mermaid | 11.17.2 | 12.3.0 |
| KaTeX | 0.16.47 | 0.19.1 |
| CodeMirror view | 6.43.13 | 6.43.15 |
| Lexical | 0.49.0 | 0.53.0 |
| xterm | 6.1.0-beta.304 | 6.1.0-beta.339 |
| Vite | 8.0.16 | 8.3.8 |
| Vitest | 4.1.8 | 5.1.1 |
| JSDOM | 29.1.1 | 31.0.1 |
| Root OpenAPI TypeScript generator | 7.4.4 | 7.13.0 |
| chi | 5.1.0 | 5.5.0 |
| coder/websocket | 1.8.14 | 1.8.15 |
| klauspost/compress | 1.20.4 | 1.20.5 |
| golang.org/x/net | 0.62.0 | 0.63.0 |
| Bundled tmux | 3.5a | 3.8 |
| Bundled libevent | 2.1.12-stable | 2.1.13-stable |
| Bundled ncurses | 6.5 | 6.6 |
| Bundled utf8proc | 2.10.0 | 2.12.0 |

Other compatible rendering, terminal addons, networking, shared UI and build/test
dependencies were refreshed with their lockfiles. The existing xterm beta family
was updated together; npm's `latest` tag points to the older 6.0 stable family.
Build Node 24.22.3, bundled Node 22.23.5 and Go 1.27.4 already matched current
patch releases of the supported branches in the official release feeds.

Two targeted overrides remove advisories the current parent packages do not
resolve themselves:

- `micromark-extension-llm-math` uses the desktop's patched KaTeX through `$katex`.
  Its HTML extension uses `renderToString`; actual Chat math and Mermaid rendering
  pass native checks. The fork's default tag is a prerelease, so its tokenizer
  stays at the supported stable version. Remove the override when its declared
  KaTeX range includes a patched release.
- Under `app-builder-lib`, only `minimatch@>=7.0.0 <11.0.1` is replaced with
  `^11.0.9`. These consumers use the named-export API. Legacy glob consumers
  retain their compatible patched 3.x/5.x implementations. Do not broaden this
  override to every minimatch or apply npm's suggested old app-builder downgrade.
  The final installed dependency tree has no override/peer errors.

## Compatibility holds

These are explicit exceptions to latest versions, not suppressed advisories:

- **SQLite 1.51.0 / goose 3.27.1:** newer tested combinations (SQLite 1.63.0,
  1.62.0 and 1.61.1 with their migration-library families) broke
  `TestMigrateRepairsRenumberedAgentInventoryHistory` and
  `TestCompletedPlanMigrationRepairsStructuredStateWithoutChangingProviderEvents`.
  Both pass on the retained pair; the complete storage suite passes. Do not
  rewrite shipped migrations to hide the regression. No migrations/schema or
  API-wire shapes changed in this refresh.
- **Go ACP SDK 0.13.5:** 0.20.0 removed/changed the unstable elicitation/MCP
  interfaces AO implements. A protocol migration is separate work.
- **Claude ACP adapter 0.70.0:** 0.110.1 removed the compiled `dist/acp-agent.js`
  layout required by AO's fail-closed packaging patches. Keep those tripwires.
  Compatible transitives were updated instead: MCP SDK 1.30.0 → 1.32.2,
  proxy-addr 2.0.7 → 2.0.8 and zod 4.4.3 → 4.6.7. Its audit is clean; the adapter
  and its pinned Claude Agent SDK 0.3.232 are retained.
- **TypeScript 5.9.3:** the latest OpenAPI generator declares a `^5.x` peer.
  Keep the existing native-preview compiler package, whose current default tag
  is unchanged, rather than force TypeScript 7 through that peer contract.
- **i18next 26 / react-i18next 17:** the latest major families broke existing
  typed translation callbacks. Their compatible resolutions have no findings.
- Excluded desktop SDK constraints are preserved to avoid unrelated source
  migrations. In particular, the unused upstream updater remains exactly
  6.8.9 because 6.8.11 changes its MacUpdater return contract. It is not shipped
  or initialized by the thin app; the entire desktop lockfile still audits clean.

## Upstream merge seams

- Forge 8 emits `.cjs` main/preload files. Keep `package.json.main`, actual
  upstream/thin preload paths and `audit-thin.mjs` in sync. Its packager hook
  takes an options object instead of callback arguments; preserve Mac labelling.
- `parsePatchFiles` now takes `{cacheKeyPrefix, throwOnError}`. Keep strict error
  behavior in the diff/review callers. Lexical node lookup no longer accepts a
  type argument: retain the runtime text-node checks. New router callbacks accept
  unknown errors, and Node socket chunks are normalized to buffers.
- ES2024 library types match APIs already used by the app; emission target stays
  ES2022. Shared product UI accepts both Motion 12 and 14 peers for other clients.
- Vitest 5 clears mocks by default. Explicit `clearMocks: false` preserves the
  established per-test lifecycle and preload module-registration fixtures.
  Async-query tests await ready controls, CSSOM tests check equivalent styles,
  and artifact native tests type through CodeMirror's keyboard input path.
- Preserve compiler/target identity in the tmux cache (build revision 6). A
  native desktop build linked against Ubuntu 26.10 glibc must not be silently
  reused as an ASB runtime. Preserve all thin capability audits and daemon tags.

## Artifacts and rollout

The root thin desktop is rebuilt and audited, and matches the independently
installed lab archive. Close the running desktop and run `./run-thin-client.sh`.
Electron fuses were read back from the packaged executable: RunAsNode,
NODE_OPTIONS, CLI inspection and extra file-protocol privileges are disabled;
OnlyLoadAppFromAsar remains enabled.
The complete native desktop suite passes, including real terminal input/paste,
fullscreen and the original workflow/security checks. Full repository unit
suites retain the separately documented baseline/environment failures.

The exact private daemon bundle has been tested on ASB in a disposable directory
and a separate tmux socket. Its schema fence matches the installed daemon, and
all scratch files/processes are removed. Following the owner's rollout approval,
production `agent-sandbox` was updated on 2026-11-24. The running executable
matches this bundle; readiness, database integrity, retained data and the
existing desktop SSH forward pass. The consistent backup and preservation
evidence are recorded in [DAEMON.md](DAEMON.md#dependency-security-refresh-rollout-2026-11-24).
Bundle:

```text
~/.ao/fork-builds/artifacts/42bc9826e97058d762ccf4e8ae50777ef0577e07-local-linux-x64.tar.gz
SHA-256 df301714355bac2e07dfda54be473ef3b290632e84e7e56d2bd0fa15fae43930
```

Follow the existing idle/backup deployment procedure in [DAEMON.md](DAEMON.md).
The completed rollout used this command, retaining the existing SSH forward:

```bash
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle \
  "$HOME/.ao/fork-builds/artifacts/42bc9826e97058d762ccf4e8ae50777ef0577e07-local-linux-x64.tar.gz" \
  --no-tunnel
```

Fresh native runtime build: use `npm --prefix frontend run build:acp-runtime`
and `npm --prefix frontend run build:tmux` on a compatible Linux builder. This
pass used checksum-verified Zig 0.17.1 with
`CC='/path/to/zig cc -target x86_64-linux-gnu.2.28'`, make and bison in temporary
build tools. Release archives are pinned to maintainer digests; ncurses was
cross-checked against GNU and maintainer mirrors. The resulting tmux imports
glibc symbols no newer than 2.27 and ran on ASB's glibc 2.39. Keep glibc dynamic;
do not revive the previously broken fully static glibc tmux build.

The runtime seed uses source `3cfda93119`; the managed builder rebuilt and stamped
the daemon from `42bc9826e9`, checked its `ao_local` dependency graph and retained
the unchanged schema fence. See VALIDATION.md for tests, hashes, screenshots and
the explicit full-suite/race/platform gaps.

Primary maintenance references:
[Electron releases](https://releases.electronjs.org/),
[Go vulnerability management](https://go.dev/doc/security/vuln/),
[Vitest migration guide](https://main.vitest.dev/guide/migration/), and
[Expo's coordinated upgrade guide](https://docs.expo.dev/workflow/upgrading-expo-sdk-walkthrough/).
