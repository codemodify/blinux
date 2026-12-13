#!/usr/bin/env bash
# Build Baseline's signed packages into a pacman repository folder.
#
#   scripts/build-packages.sh [VERSION]
#
# Output: build/repository. The first run creates a development signing key in
# .dev-key, which is never committed. It is not a key for public releases.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
version="${1:-0.1.$(git -C "$root" rev-list --count HEAD)}"
[[ "$version" =~ ^[0-9][0-9.]*$ ]] || { echo "build-packages: invalid version $version" >&2; exit 2; }
build="$root/build"
export GNUPGHOME="$root/.dev-key"
if [[ ! -d "$GNUPGHOME" ]]; then
  install -dm700 "$GNUPGHOME"
  gpg --batch --quiet --passphrase '' --quick-generate-key 'Baseline Linux development packages' ed25519 sign never
fi
key="$(gpg --batch --list-keys --with-colons | awk -F: '$1 == "fpr" { print $10; exit }')"

mkdir -p "$build/keyring" "$build/repository"
gpg --batch --yes --output "$build/keyring/baseline.gpg" --export "$key"
printf '%s:4:\n' "$key" >"$build/keyring/baseline-trusted"

# The settings and installer programs build against the local goframework until the
# version they need is published.
framework="${GOFRAMEWORK:-$HOME/go/src/goframework.io}"
for module in system-config installer; do
  python3 "$framework/tools/app-workspace.py" "$root/$module" >/dev/null
done
(cd "$root/installer" && go work use ../system-config)

work="$(mktemp -d "$build/makepkg.XXXXXX")"
trap 'rm -rf "$work"; gpgconf --kill all 2>/dev/null || true' EXIT
cp "$root/packaging/PKGBUILD" "$root/packaging/baseline-keyring.install" "$work/"
mkdir "$work/out"
(cd "$work" && BASELINE_SOURCE="$root" BASELINE_VERSION="$version" BASELINE_KEYRING="$build/keyring" \
  PKGDEST="$work/out" SRCDEST="$work" BUILDDIR="$work/tmp" PACKAGER='Baseline Linux development' PKGEXT=.pkg.tar.zst \
  makepkg --nodeps --sign --key "$key" --noconfirm)

# Only the newest set is offered. Machines keep the previous packages themselves.
rm -f "$build/repository"/*
mv "$work/out"/* "$build/repository/"
(cd "$build/repository" && repo-add --quiet --sign --key "$key" baseline.db.tar.gz ./*.pkg.tar.zst)
printf 'Baseline packages %s: %s\n' "$version" "$build/repository"
