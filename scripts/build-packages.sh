#!/usr/bin/env bash
# Build alinux's and blinux's signed packages into build/repository, with alinux's
# scripts/build-packages.gos: it takes the same options, see there.
set -euo pipefail
if [[ " $* " == *" --print-key "* ]]; then
  alinux="$(realpath -e "${ALINUX:-$(dirname "${BASH_SOURCE[0]}")/../../alinux}")"
  exec "$alinux/scripts/gos.sh" "$alinux/scripts/build-packages.gos" "$@"
fi
. "$(dirname "${BASH_SOURCE[0]}")/layer.sh" "$@"
"$alinux/scripts/gos.sh" "$alinux/scripts/build-packages.gos" --packages "$layer" "$@"
