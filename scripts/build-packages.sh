#!/usr/bin/env bash
# Build alinux's and blinux's signed packages into build/repository, with alinux's
# scripts/build-packages.sh: it takes the same options, see there.
set -euo pipefail
if [[ " $* " == *" --print-key "* ]]; then
  exec "$(realpath -e "${ALINUX:-$(dirname "${BASH_SOURCE[0]}")/../../alinux}")/scripts/build-packages.sh" "$@"
fi
. "$(dirname "${BASH_SOURCE[0]}")/layer.sh" "$@"
"$alinux/scripts/build-packages.sh" --packages "$layer" "$@"
