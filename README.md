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
| `system-config` | Show and change settings, see [docs/system-config.md](docs/system-config.md) |
| `system-config-tui` | The same in a window |
| `baseline-install-tui` | Install to a disk. The installer image opens it by itself |
| `baseline-install` | Install to a disk from the command line or a script |
| `sudo baseline-update` | Prepare the latest system for the next restart |
| `sudo baseline-update back` | Return to the previous system |
| `baseline-update status` | Show the systems on this machine |
| `baseline-sandbox` | Install and run sandboxed apps, see [docs/sandbox.md](docs/sandbox.md) |

Arch packages that cannot run in a sandbox, such as drivers, are added with
`system-config do updates add name=PACKAGE`. The next update builds them into the new system.

## Layout

| Folder | Contents |
|---|---|
| `updater/` | Install, update and boot selection |
| `sandbox/` | Sandboxed apps |
| `system-config/` | Settings: the engine, the Linux part, command line and window |
| `installer/` | The installer window and command |
| `packages/` | Arch packages in the system and on the installer image |
| `packaging/` | How Baseline's own software becomes pacman packages |
| `iso/` | The installer image |
| `scripts/` | Builds and VM tests |

## Build and test

Needs an Arch machine with `archiso`, Go and `libseccomp`. Nothing runs as root.

```sh
(cd updater && go vet ./... && go test -race ./...)
(cd sandbox && go vet ./... && go test -race ./...)
(cd system-config && go vet ./... && go test -race ./...)
(cd installer && go vet ./... && go test -race ./...)

scripts/build-iso.sh                       # build/out/*.iso, from current Arch
```

The VM test installs an older Arch and updates it, so its image uses a past date. Its machine
takes 12G of memory (and runs another inside it): give the command at least 14G.

```sh
scripts/build-iso.sh --arch-date 2026-11-22
scripts/qemu-generation-e2e.py --iso build/out/*.iso --out build/e2e \
  --baseline-date 2026-11-22 --update-date 2026-12-12
```

The settings test installs through the installer window, then changes settings from the
command line and the window. It works with either image:

```sh
scripts/qemu-settings-e2e.py --iso build/out/*.iso --out build/settings
```

`system-config` and `installer` use goframework from a local checkout:
`$GOFRAMEWORK`, or `~/go/src/goframework.io`. `scripts/build-packages.sh` writes the
`go.work` files for it.

A distribution built on Baseline is one file, see [distro-format.md](distro-format.md).
`scripts/build-iso.sh` and both VM tests accept it with `--distro`.

The build signs packages with a development key that it creates in `.dev-key`. That
folder is never committed, and the key is not meant for public releases.
`BASELINE_SIGNING_HOME` names the GnuPG folder of another key, a release key, which
the build then signs with; it never creates one there. Machines follow an update channel
when the definition file names one (`source`).
