#!/usr/bin/env bash
set -euo pipefail
# Build this working directory by default; --ref HEAD selects committed source.
# Usage: ./deploy-asb-daemon.sh SANDBOX [--ref REF] [--no-tunnel]
exec python3 "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/scripts/asb-daemon.py" deploy "$@"
