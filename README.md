# blinux

[alinux](https://github.com/codemodify/alinux) made hard to break, for machines that
people use every day. Desktop distributions such as
[clinux](https://github.com/codemodify/clinux) are built on it.

| Layer | Adds |
|---|---|
| alinux | Arch with `system-config`, `system-update` and `system-installer` |
| blinux | what is below, on top of alinux |
| clinux | the desktop, Terminal and App Katalog |

blinux adds:

- **Sandboxes** for apps, separate from the system: `system-sandbox`, see
  [docs/sandbox.md](docs/sandbox.md).
- **Two system copies.** An update builds the copy that is not in use, checks it in a
  container, and tries it once at the next restart. If anything fails, the
  machine stays on the copy that works. `system-update back` returns to the previous one.
- **A data partition** with the homes, optionally encrypted; Secure Boot with the
  machine's own keys; hibernation.

The tools for all of this are alinux's; blinux is the package that turns them on.

## Layout

| Folder | Contents |
|---|---|
| `sandbox/` | `system-sandbox` |
| `packages/layer.txt` | Arch packages blinux adds to alinux's |
| `packaging/` | The `blinux` and `system-sandbox` packages |
| `scripts/` | Builds, on alinux's scripts |

## Build and test

alinux is expected next to this repository, or where `ALINUX` says.

```sh
(cd sandbox && go vet ./... && go test -race ./...)
../alinux/scripts/gos.sh scripts/build-packages.gos   # build/repository: alinux's and blinux's packages
../alinux/scripts/gos.sh scripts/build-iso.gos        # build/out/*.iso, an image that installs blinux
sandbox/tests/qemu-e2e.gos --iso build/out/*.iso --out build/sandbox-e2e   # Go Script, gos 85adf96 or later
../alinux/scripts/gos.sh scripts/try-vm.gos new DISK_FOLDER   # try it by hand in a window: see the script
```

Both scripts take alinux's options (`--distro FILE`, `--packages DIR`, `--version`,
`--arch-date`): a spinoff whose `parent` is `blinux` builds through them.
