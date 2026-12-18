# Sourced by blinux's build scripts: builds blinux's own packages into
# build/layer-packages, and finds alinux.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
alinux="$(realpath -e "${ALINUX:-$root/../alinux}")"
export ALINUX_BUILD="$root/build" ALINUX_LAYER=blinux
version=""
# build-iso.sh takes --version VERSION; build-packages a bare VERSION. Options take a value.
for ((i = 1; i <= $#; i++)); do
  case "${!i}" in
    --version) j=$((i + 1)); version="${!j}"; i=$j ;;
    --*) i=$((i + 1)) ;;
    *) version="${!i}" ;;
  esac
done
# Unnamed, the version is alinux's: blinux's packages move with it.
version="${version:-0.1.$(git -C "$alinux" rev-list --count HEAD)}"
layer="$root/build/layer-packages"
work="$(mktemp -d "$root/build/makepkg.XXXXXX" 2>/dev/null || { mkdir -p "$root/build" && mktemp -d "$root/build/makepkg.XXXXXX"; })"
trap 'rm -rf "$work"' EXIT
cp "$root/packaging/PKGBUILD" "$work/"
# Go Script is worked on in its own repository. blinux ships the commit alinux's
# scripts build with (its scripts/gos.sh).
gos_commit="$(sed -n 's/^gos_commit=//p' "$alinux/scripts/gos.sh")"
[[ -n "$gos_commit" ]] || { echo "blinux: alinux's scripts/gos.sh names no gos commit" >&2; exit 1; }
mkdir "$work/gos"
git -C "$(realpath -e "${GOS:-$root/../gos}")" archive "$gos_commit" | tar -x -C "$work/gos"
(cd "$work" && GOS_SOURCE="$work/gos" BLINUX_SOURCE="$root" BLINUX_VERSION="$version" PKGDEST="$work/out" SRCDEST="$work" \
  BUILDDIR="$work/tmp" PACKAGER='blinux development' PKGEXT=.pkg.tar.zst makepkg --nodeps --noconfirm >&2)
rm -rf "$layer"
mv "$work/out" "$layer"
