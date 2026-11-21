#!/usr/bin/env bash
# Launch only the packaged thin client; no Node, build step, or local daemon.
set -euo pipefail

if [[ "${1:-}" == '-h' || "${1:-}" == '--help' ]]; then
	printf '%s\n' 'Usage: ./run-thin-client.sh [Electron arguments]' \
		'Runs the packaged AO Remote built by ./install-thin-client.sh.' \
		'State defaults to ~/.ao/thin-client; override with AO_THIN_DATA_DIR.'
	exit 0
fi

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
case "$(uname -s)" in
	Linux) platform='linux' ;;
	Darwin) platform='darwin' ;;
	*) printf '%s\n' 'This launcher supports Linux and macOS.' >&2; exit 1 ;;
esac
case "$(uname -m)" in
	x86_64|amd64) arch='x64' ;;
	aarch64|arm64) arch='arm64' ;;
	*) printf '%s\n' 'Unsupported CPU architecture.' >&2; exit 1 ;;
esac

app_dir="$repo_root/frontend/out/ao-remote-$platform-$arch"
if [[ "$platform" == darwin ]]; then
	executable="$app_dir/ao-remote.app/Contents/MacOS/ao-remote"
else
	executable="$app_dir/ao-remote"
fi
if [[ ! -x "$executable" ]]; then
	printf 'AO Remote has not been built for %s/%s. Run:\n  %s/install-thin-client.sh\n' "$platform" "$arch" "$repo_root" >&2
	exit 1
fi

# AO_DATA_DIR can be inherited from the full upstream app. Require the dedicated
# override here so starting this client cannot accidentally reuse that app's data.
export AO_DATA_DIR="${AO_THIN_DATA_DIR:-$HOME/.ao/thin-client}"
[[ "$AO_DATA_DIR" == /* ]] || { printf '%s\n' 'AO_THIN_DATA_DIR must be an absolute path.' >&2; exit 2; }
unset ELECTRON_RUN_AS_NODE
unset CHROME_DEVEL_SANDBOX # An inherited empty value disables the setuid sandbox.
if [[ "$platform" == linux ]]; then
	bash "$repo_root/scripts/prepare-thin-sandbox.sh" "$app_dir"
fi
exec "$executable" "$@"
