#!/usr/bin/env bash
# Build AO Remote in this checkout without installing or starting a local daemon.
set -euo pipefail

usage() {
	printf '%s\n' 'Usage: ./install-thin-client.sh' \
		'Installs pinned dependencies, checks, builds, and audits AO Remote.' \
		'Bootstraps a verified Node 24 under ~/.ao/thin-client/build-tools if needed.' \
		'Set AO_THIN_DATA_DIR to use a different absolute thin-client state directory.'
}
if (($#)); then
	case "$1" in
		-h|--help) usage; exit 0 ;;
		*) usage >&2; exit 2 ;;
	esac
fi

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
thin_data_dir="${AO_THIN_DATA_DIR:-$HOME/.ao/thin-client}"
[[ "$thin_data_dir" == /* ]] || { printf '%s\n' 'AO_THIN_DATA_DIR must be an absolute path.' >&2; exit 2; }
tools_dir="$thin_data_dir/build-tools"
node_version='24.22.3'
case "$(uname -s)" in
	Linux) platform='linux' ;;
	Darwin) platform='darwin' ;;
	*) printf '%s\n' 'This installer supports Linux and macOS.' >&2; exit 1 ;;
esac
case "$(uname -m)" in
	x86_64|amd64) arch='x64' ;;
	aarch64|arm64) arch='arm64' ;;
	*) printf '%s\n' 'Unsupported CPU architecture.' >&2; exit 1 ;;
esac

umask 077
node_stage=''
cleanup() {
	if [[ -n "$node_stage" ]]; then rm -rf -- "$node_stage"; fi
}
trap cleanup EXIT

if ! command -v node >/dev/null || ! command -v npm >/dev/null || [[ "$(node -p 'process.versions.node.split(".")[0]')" != 24 ]]; then
	node_name="node-v$node_version-$platform-$arch"
	node_dir="$tools_dir/$node_name"
	if [[ ! -x "$node_dir/bin/node" || ! -x "$node_dir/bin/npm" ]]; then
		for tool in curl tar awk; do
			command -v "$tool" >/dev/null || { printf '%s is required to bootstrap Node.\n' "$tool" >&2; exit 1; }
		done
		if ! command -v sha256sum >/dev/null && ! command -v shasum >/dev/null; then
			printf '%s\n' 'sha256sum or shasum is required to verify the Node download.' >&2; exit 1
		fi
		[[ ! -e "$node_dir" ]] || { printf 'Incomplete Node installation at %s; move it aside and retry.\n' "$node_dir" >&2; exit 1; }
		mkdir -p "$tools_dir"
		node_stage="$(mktemp -d "$tools_dir/.node-install.XXXXXX")"
		archive="$node_name.tar.gz"
		base_url="https://nodejs.org/dist/v$node_version"
		printf 'Installing Node %s under %s\n' "$node_version" "$tools_dir"
		curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
			"$base_url/SHASUMS256.txt" -o "$node_stage/SHASUMS256.txt"
		curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
			"$base_url/$archive" -o "$node_stage/$archive"
		expected="$(awk -v archive="$archive" '$2 == archive { print $1 }' "$node_stage/SHASUMS256.txt")"
		if command -v sha256sum >/dev/null; then
			actual="$(sha256sum "$node_stage/$archive")"
		else
			actual="$(shasum -a 256 "$node_stage/$archive")"
		fi
		[[ "$expected" =~ ^[[:xdigit:]]{64}$ && "${actual%% *}" == "$expected" ]] || {
			printf '%s\n' 'Node download checksum verification failed; nothing was installed.' >&2; exit 1
		}
		tar -xzf "$node_stage/$archive" -C "$node_stage"
		mv -- "$node_stage/$node_name" "$node_dir"
	fi
	export PATH="$node_dir/bin:$PATH"
fi

command -v git >/dev/null || { printf '%s\n' 'Git is required to install the locked frontend dependencies.' >&2; exit 1; }
export npm_config_cache="${npm_config_cache:-$tools_dir/npm-cache}"
export electron_config_cache="${electron_config_cache:-$tools_dir/electron-cache}"
# The app is built for this host; ignore an os/cpu override from a user .npmrc,
# which would otherwise install another platform's native build tools.
export npm_config_os="$platform" npm_config_cpu="$arch"
printf 'Using Node %s and npm %s\n' "$(node --version)" "$(npm --version)"

# The thin build has no native execution dependencies. Skip dependency lifecycle
# scripts, including excluded SQLite/agent tooling; Forge downloads Electron.
for package_dir in "$repo_root/packages/product-ui" "$repo_root/frontend"; do
	npm --prefix "$package_dir" ci --ignore-scripts --no-audit --no-fund
done
npm --prefix "$repo_root/frontend" run thin:test
npm --prefix "$repo_root/frontend" run typecheck
npm --prefix "$repo_root/frontend" run thin:package
npm --prefix "$repo_root/frontend" run thin:audit
if [[ "$platform" == linux ]]; then
	bash "$repo_root/scripts/prepare-thin-sandbox.sh" "$repo_root/frontend/out/ao-remote-$platform-$arch"
fi
printf '\nAO Remote is ready. Run:\n  %s/run-thin-client.sh\n' "$repo_root"
