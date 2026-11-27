#!/usr/bin/env bash
# Update the separately managed local host; the thin desktop starts no daemon.
set -euo pipefail
exec python3 "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/scripts/local-daemon.py" "$@"
