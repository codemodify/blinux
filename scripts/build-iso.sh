#!/usr/bin/env bash
# Build the terminal installer image. Needs archiso and user namespaces, not root.
#
#   scripts/build-iso.sh [--arch-date YYYY-MM-DD]
#
# --arch-date uses the Arch Linux archive of that day instead of the current
# mirrors. Tests use it to install an older system and then update it.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
build="$root/build"
# mkarchiso leaves files owned by the namespace's mapped users.
remove_work() { unshare --user --map-auto --map-root-user -- rm -rf "$build/work"; }
if [[ "$EUID" -ne 0 ]]; then
  [[ $# -eq 0 || ( $# -eq 2 && "$1" == --arch-date && "$2" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ) ]] || { sed -n '2,7s/^# \{0,1\}//p' "$0" >&2; exit 2; }
  mkdir -p "$build"
  if [[ $# -eq 2 ]]; then
    printf 'Server = https://archive.archlinux.org/repos/%s/$repo/os/$arch\n' "${2//-//}" >"$build/mirrorlist"
  else
    grep -E '^Server' /etc/pacman.d/mirrorlist >"$build/mirrorlist"
  fi
  "$root/scripts/build-packages.sh"
  # The offline package set is prepared as root of a private user namespace.
  unshare --user --map-root-user -- "$0" --stage
  remove_work
  rm -rf "$build/out"
  mkarchiso -v -w "$build/work" -o "$build/out" "$build/profile"
  remove_work
  ls -lh "$build/out"
  exit
fi
[[ "${1:-}" == --stage ]] || { echo 'build-iso: run as an ordinary user' >&2; exit 2; }

# A keyring of our own: neither the host's trust nor its files are changed.
rm -rf "$build/gnupg" "$build/keyrings"
mkdir -p "$build/keyrings" "$build/cache"
cp /usr/share/pacman/keyrings/archlinux* "$build/keyring"/baseline* "$build/keyrings/"
pacman-key --gpgdir "$build/gnupg" --init
pacman-key --gpgdir "$build/gnupg" --populate-from "$build/keyrings" --populate archlinux baseline
gpgconf --homedir "$build/gnupg" --kill all

# Our packages can be rebuilt under the same version; never use an older build.
rm -f "$build/cache"/baseline*
rm -rf "$build/profile"
cp -a "$root/iso" "$build/profile"
cat >"$build/profile/pacman.conf" <<CONF
[options]
Architecture = x86_64
ParallelDownloads = 8
DisableDownloadTimeout
DisableSandbox
CacheDir = $build/cache
GPGDir = $build/gnupg
SigLevel = Required DatabaseOptional
LocalFileSigLevel = Required
[baseline]
SigLevel = Required
Server = file://$build/repository
[core]
Include = $build/mirrorlist
[extra]
Include = $build/mirrorlist
CONF
sed 's/#.*//' "$root/packages/live.txt" | awk 'NF { print $1 }' >"$build/profile/packages.x86_64"
install -Dm644 "$build/mirrorlist" "$build/profile/airootfs/usr/share/baseline/mirrorlist"

share="$build/profile/airootfs/usr/share/baseline"
mkdir -p "$share/offline-install/packages" "$share/repository"
cp -a "$build/repository/." "$share/repository/"

plan="$(mktemp -d "$build/plan.XXXXXX")"
trap 'rm -rf "$plan"' EXIT
mkdir -p "$plan/root" "$plan/db/local"
pac=(pacman --config "$build/profile/pacman.conf" --root "$plan/root" --dbpath "$plan/db" --logfile "$plan/log" --noconfirm)
"${pac[@]}" -Sy
"${pac[@]}" -Sp --print-format '%l' baseline >"$share/offline-install/package-urls.txt"
"${pac[@]}" -Sw baseline
python3 -I - "$share/offline-install" "$plan/db/sync" "$build/cache" "$build/repository" <<'PY'
from hashlib import sha256
from pathlib import Path
from urllib.parse import unquote, urlparse
import json, shutil, sys

offline, sync, *sources = map(Path, sys.argv[1:])
hashes = {}
for url in (offline / "package-urls.txt").read_text().splitlines():
    name = Path(unquote(urlparse(url.strip()).path)).name
    for item in (name, name + ".sig"):
        found = next((s / item for s in sources if (s / item).is_file()), None)
        if not found:
            raise SystemExit(f"signed package file is missing: {item}")
        shutil.copy2(found, offline / "packages" / item)
    hashes[name] = sha256((offline / "packages" / name).read_bytes()).hexdigest()
(offline / "archives.json").write_text(json.dumps(hashes, indent=2, sort_keys=True) + "\n")
(offline / "repositories.json").write_text(json.dumps(
    {p.name: sha256(p.read_bytes()).hexdigest() for p in sorted(sync.iterdir())}, indent=2) + "\n")
print(f"Prepared {len(hashes)} signed packages for offline installation")
PY
