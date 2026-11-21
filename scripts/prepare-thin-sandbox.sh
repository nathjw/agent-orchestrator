#!/usr/bin/env bash
# Configure only this checkout's Linux Electron output; never change system policy.
set -euo pipefail
[[ "$(uname -s)" == Linux ]] || exit 0
[[ $# == 1 && -d "$1" ]] || { printf '%s\n' 'Usage: prepare-thin-sandbox.sh <Electron directory>' >&2; exit 2; }

sandbox="$1/chrome-sandbox"
configured() {
	[[ -f "$1" && -x "$1" && "$(stat -Lc '%u:%a' -- "$1")" == '0:4755' ]]
}
if configured "$sandbox"; then exit 0; fi

# Chromium prefers the adjacent helper over CHROME_DEVEL_SANDBOX. Link to an
# existing, OS-managed helper rather than installing a new setuid executable.
for candidate in /opt/google/chrome/chrome-sandbox /usr/lib/chromium/chrome-sandbox /usr/lib/chromium-browser/chrome-sandbox; do
	if configured "$candidate"; then
		ln -sfn -- "$candidate" "$sandbox"
		printf 'Using system Chromium sandbox helper: %s\n' "$candidate" >&2
		exit 0
	fi
done

# Some systems permit Electron to create its own unprivileged namespaces. Let
# Chromium enforce that boundary: a per-app AppArmor policy cannot be inferred
# from a probe launched under this shell's policy.
printf '%s\n' 'No configured system Chromium helper found; Electron will require permitted user namespaces.' \
	'If launch fails, see docs/thin-client/README.md (Linux sandbox). Sandboxing stays enabled.' >&2
