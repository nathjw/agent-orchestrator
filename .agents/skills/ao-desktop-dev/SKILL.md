---
name: ao-desktop-dev
description: Launch and verify the real thin Electron client against an independently managed remote daemon, using isolated desktop state.
---

# Thin desktop verification

Read `docs/development.md` and `docs/security.md`. Inspect `frontend/package.json`, `frontend/src/thin-client/main.ts`, and `frontend/forge.config.ts` when launch behavior matters.

Use a separate checkout with its own dependencies and a scratch `AO_DATA_DIR`. Install from the repository root with `npm ci` and launch `npm --prefix frontend run thin:dev` in a foreground process. Keep its output available. Never symlink another checkout's dependencies or disable Electron's sandbox.

The desktop does not start a daemon. Pair it to an independently managed test host. Do not point a dev daemon at production data, stop the installed service, or alter real sessions merely to demonstrate the UI. If the user explicitly requests inspection of an existing host, connect through the normal authenticated remote path.

Verify the actual window, selected host and tested checkout before recording screenshots. Capture before and after with the same window dimensions and comparable data. Keep credentials and private content out of captures; do not commit screenshots.

For restarts, stop only the verified process launched for this checkout. Do not kill all Electron processes. Diagnose renderer errors from launcher output and the app's console; inspect only relevant environment values, never dump credentials. Report missing native display/runtime access as a verification gap.
