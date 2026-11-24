#!/usr/bin/env bash
set -euo pipefail
# Build all host components in Docker. No sandbox argument is needed.
exec python3 "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/scripts/asb-daemon.py" build "$@"
