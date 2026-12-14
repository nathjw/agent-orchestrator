#!/usr/bin/env bash
# Launch only the packaged thin client; no Node, build step, or local daemon.
set -euo pipefail

if [[ "${1:-}" == '-h' || "${1:-}" == '--help' ]]; then
	printf '%s\n' 'Usage: ./run-thin-client.sh [Electron arguments]' \
		'Runs the packaged Agent Orchestrator built by ./install-thin-client.sh.' \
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
	printf 'Agent Orchestrator has not been built for %s/%s. Run:\n  %s/install-thin-client.sh\n' "$platform" "$arch" "$repo_root" >&2
	exit 1
fi

# AO_DATA_DIR can be inherited from the full upstream app. Require the dedicated
# override here so starting this client cannot accidentally reuse that app's data.
export AO_DATA_DIR="${AO_THIN_DATA_DIR:-$HOME/.ao/thin-client}"
[[ "$AO_DATA_DIR" == /* ]] || { printf '%s\n' 'AO_THIN_DATA_DIR must be an absolute path.' >&2; exit 2; }
unset ELECTRON_RUN_AS_NODE
unset CHROME_DEVEL_SANDBOX # An inherited empty value disables the setuid sandbox.

# Quote one Exec argument. The desktop entry specification reserves spaces,
# quotes, backslashes, dollar signs and backticks; a literal percent sign is a
# field-code escape, so double it before quoting the whole argument. The general
# string escape rule is applied before argument parsing, so every backslash the
# quoting step adds must be doubled again for the file.
desktop_quote() {
	local value="$1"
	value="${value//%/%%}"
	value="${value//\\/\\\\}"
	value="${value//\"/\\\"}"
	value="${value//\$/\\\$}"
	value="${value//\`/\\\`}"
	value="${value//\\/\\\\}"
	printf '"%s"' "$value"
}

# GNOME and other Wayland compositors match a running window to a .desktop entry
# by WM_CLASS. Without one the taskbar falls back to a generic icon, so install
# a per-user entry and icon for the packaged app. Failure here must not stop the
# client from starting.
install_desktop_entry() {
	local data_home="${XDG_DATA_HOME:-$HOME/.local/share}"
	local applications="$data_home/applications"
	local icon_dir="$data_home/icons/hicolor/512x512/apps"
	local desktop="$applications/ao-remote.desktop"
	local icon="$icon_dir/ao-remote.png"
	local source_icon="$app_dir/resources/icon.png"
	[[ -f "$source_icon" ]] || return 0
	mkdir -p -- "$applications" "$icon_dir" || return 0
	install -m 0644 -- "$source_icon" "$icon" || return 0
	local temporary
	temporary="$(mktemp -- "$applications/.ao-remote.desktop.XXXXXX")" || return 0
	cat > "$temporary" <<EOF || { rm -f -- "$temporary"; return 0; }
[Desktop Entry]
Type=Application
Name=Agent Orchestrator
Comment=Thin Electron client for an independently managed Agent Orchestrator daemon
Exec=env $(desktop_quote "AO_DATA_DIR=$AO_DATA_DIR") $(desktop_quote "$executable")
Icon=ao-remote
StartupNotify=true
StartupWMClass=orchestrator
Categories=Development;
EOF
	mv -f -- "$temporary" "$desktop" || { rm -f -- "$temporary"; return 0; }
	command -v update-desktop-database >/dev/null && update-desktop-database "$applications" >/dev/null 2>&1 || true
	command -v gtk-update-icon-cache >/dev/null && gtk-update-icon-cache -f -t "$data_home/icons/hicolor" >/dev/null 2>&1 || true
}

if [[ "$platform" == linux ]]; then
	helper="$(bash "$repo_root/scripts/prepare-thin-sandbox.sh" "$app_dir")"
	if [[ -n "$helper" ]]; then export CHROME_DEVEL_SANDBOX="$helper"; fi
	if [[ -z "${AO_MANAGED_CLIENT_ROOT:-}" ]]; then
		install_desktop_entry || printf '%s\n' 'Could not install the desktop entry; the taskbar icon may be generic.' >&2
	fi
fi
exec "$executable" "$@"
