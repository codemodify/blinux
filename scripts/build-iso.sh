#!/usr/bin/env bash
# Build an installer image that installs blinux, with alinux's scripts/build-iso.gos:
# it takes the same options, see there. Output: build/out.
set -euo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/layer.sh" "$@"
"$alinux/scripts/gos.sh" "$alinux/scripts/build-iso.gos" --packages "$layer" "$@"
