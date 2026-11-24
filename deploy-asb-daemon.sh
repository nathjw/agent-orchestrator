#!/usr/bin/env bash
set -euo pipefail
# Usage: ./deploy-asb-daemon.sh SANDBOX [--ref HEAD] [--no-tunnel]
exec python3 "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/scripts/asb-daemon.py" deploy "$@"
