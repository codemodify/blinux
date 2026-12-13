# Baseline Linux

An Arch-based operating system that is hard to break. It is used from a terminal, and
desktop distributions such as CodaLinux are built on top of it.

- The disk holds two complete, read-only systems. An update builds the one that is not
  in use, checks it in a virtual machine, and tries it once at the next restart. If
  anything fails, the machine stays on the system that works.
- `baseline-update back` returns to the system used before the last update.
- Apps are installed into sandboxes, separate from the system.

This is an early version for its developers. Do not install it on a disk whose
contents matter. The design and its state are in [design.md](design.md).

## Commands

| Command | Purpose |
|---|---|
| `baseline-install` | Install to a disk, from the installer image |
| `sudo baseline-update` | Prepare the latest system for the next restart |
| `sudo baseline-update back` | Return to the previous system |
| `baseline-update status` | Show the systems on this machine |
| `baseline-sandbox` | Install and run sandboxed apps, see [docs/sandbox.md](docs/sandbox.md) |

Extra Arch packages that cannot run in a sandbox, such as drivers, go one per line into
`/etc/baseline/extra-packages.txt`. The next update builds them into the new system.

## Layout

| Folder | Contents |
|---|---|
| `updater/` | Install, update and boot selection |
| `sandbox/` | Sandboxed apps |
| `installer/` | Disk selection and the installer command |
| `packages/` | Arch packages in the system and on the installer image |
| `packaging/` | How Baseline's own software becomes pacman packages |
| `iso/` | The installer image |
| `scripts/` | Builds and VM tests |

## Build and test

Needs an Arch machine with `archiso`, Go and `libseccomp`. Nothing runs as root.

```sh
(cd updater && go vet ./... && go test -race ./...)
(cd sandbox && go vet ./... && go test -race ./...)
python3 installer/baseline-install-layout_test.py

scripts/build-iso.sh                       # build/out/*.iso, from current Arch
```

The VM test installs an older Arch and updates it, so its image uses a past date:

```sh
scripts/build-iso.sh --arch-date 2026-11-22
scripts/qemu-generation-e2e.py --iso build/out/*.iso --out build/e2e \
  --baseline-date 2026-11-22 --update-date 2026-12-12
```

The build signs packages with a development key that it creates in `.dev-key`. That
folder is never committed, and the key is not meant for public releases.
