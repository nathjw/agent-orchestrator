# Dependency security refresh

Started 2026-11-24. Preserve the private desktop/`ao_local` security boundaries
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
are separate from the private desktop/daemon distribution; final scope and
remaining findings will be recorded after validation.

Primary maintenance references:
[Electron releases](https://releases.electronjs.org/),
[Go vulnerability management](https://go.dev/doc/security/vuln/),
[Vitest migration guide](https://main.vitest.dev/guide/migration/), and
[Expo's coordinated upgrade guide](https://docs.expo.dev/workflow/upgrading-expo-sdk-walkthrough/).
