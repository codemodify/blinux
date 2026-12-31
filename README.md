# blinux

blinux is [alinux](https://github.com/codemodify/alinux) made hard to break, for
machines that people use every day. An update can never leave the machine unable to
start, apps run in sandboxes apart from the system, and the data can be encrypted. It
has no graphical desktop: its desktop is the Terminal Workspace, on the text console.
[clinux](https://github.com/codemodify/clinux) adds a graphical desktop on top of it.

blinux is part of **Coda Linux**, a family of three distributions. Each one contains the
one before it:

| Distribution | What it is | For | Repository |
|---|---|---|---|
| **alinux** | Arch Linux, with tools to install, update and configure it | servers, cloud machines, containers | [alinux](https://github.com/codemodify/alinux) |
| **blinux** | alinux, made hard to break: two system copies, sandboxed apps, encryption | machines used every day, from the terminal | this one |
| **clinux** | blinux, with a graphical desktop | desktop PCs and laptops | [clinux](https://github.com/codemodify/clinux) |

> Early version, for developers. It has been tested in virtual machines only. Do not
> install it on a disk whose contents matter.

## Download, install, update

blinux is in **beta**. Get the installer image from the [latest release](https://github.com/codemodify/blinux/releases/latest): download all of its `.zip` parts into one folder and open the `.zip` with 7-Zip, Keka, The Unarchiver or `7z x`. Write the ISO to a USB stick and start the PC from it, with Secure Boot off (beta builds are signed with a development key). It installs from a text installer, with or without disk encryption. x86_64 PCs with UEFI.

If the installer does not work on a PC, its logs are already on the stick: during the beta the installer image adds a partition named CODA-LOGS to the stick, in the room after the image, and keeps every start's logs there in a folder of its own, also when the PC hangs and is switched off. Plug the stick into any computer, copy the folder of that start, and attach it to an [issue](https://github.com/codemodify/blinux/issues). Ctrl+Alt+F2 opens a shell on the installer image.

Installed machines update with `sudo system-update`, then a restart. Updates come from this repository's [update channel](https://github.com/codemodify/blinux/releases/tag/channel) and from Arch.

## What a blinux machine has, beyond alinux

- **Two system copies** (`system-a`, `system-b`). An update builds the copy that is not
  in use, checks it in a container, and starts it once at the next restart. If it fails,
  the machine goes back to the copy that worked. `system-update back` returns to the
  previous copy at any time.
- **A data partition** (`system-data`) with the homes and the settings, kept apart from
  the system. It can be encrypted (LUKS2).
- **Secure Boot** with keys made for the machine itself, and **hibernation**.
- **Sandboxed apps**, from Arch packages, kept apart from the system.
- **The Terminal Workspace**: tiled and floating terminal windows on the text console.

The install, update and settings tools are alinux's; the `blinux` package turns these
features on.

## Components

Each package below is built from this repository.

| Package | Program | What it does |
|---|---|---|
| `blinux` | | The complete blinux system: alinux's packages and the ones below, and the mark that makes alinux's tools use two system copies |
| `system-sandbox` | `system-sandbox` | Makes sandboxes, installs Arch packages (and the AUR's, built in a sandbox of their own) into them and runs their apps, apart from the system ([docs/sandbox.md](docs/sandbox.md)) |
| | `system-sandbox-init` | The first process inside a sandbox |
| `terminal-workspace-environment` | `terminal-workspace-environment` | The Terminal Workspace: workspaces of tiled and floating terminal windows, with menus, a launcher and a lock screen ([docs/terminal-workspace.md](docs/terminal-workspace.md)) |
| | `terminal-workspace-environmentd` | The service that owns a person's workspaces, their windows and layouts, and brings them back after a logout or a restart |
| | `terminal-workspace-console` | Draws the workspace on the graphics card in place of the text console, with real fonts, true colour, pictures and the mouse |
| `terminald` | `terminald` | Keeps terminal sessions running after their window closes, until logout or longer |
| | `terminal-tui` | Shows those sessions in any terminal, over SSH too |
| `gos` | `gos` | Go Script: runs scripts written in Go (`gos script.gos`) |

Besides Arch's packages, blinux adds `bubblewrap` (for the sandboxes) and `go` (for Go
Script) to alinux.

The `display` folder is a library, not a program: the graphics card through KMS, the
devices a login session may use, the mouse, and passwords checked at a lock screen. The
Terminal Workspace uses it, and so does clinux's display.

## Folders

| Folder | Contents |
|---|---|
| `sandbox/` | `system-sandbox`, its tests, and each sandboxed app's description (`apps.d/`) |
| `workspace/` | The Terminal Workspace's three programs |
| `display/` | The screen, input and lock-screen library |
| `packages/layer.txt` | The Arch packages blinux adds to alinux's |
| `packaging/` | The PKGBUILD for the packages above |
| `scripts/` | Builds and a VM to try it by hand, on alinux's scripts |
| `docs/` | The sandbox and the Terminal Workspace |

## Build and test

alinux must be next to this repository, or where `ALINUX` says.

```sh
(cd sandbox && go vet ./... && go test -race ./...)
../alinux/scripts/gos.sh scripts/build-packages.gos   # build/repository: alinux's and blinux's packages
../alinux/scripts/gos.sh scripts/build-iso.gos        # build/out/*.iso, the image that installs blinux
sandbox/tests/qemu-e2e.gos --iso build/out/*.iso --out build/sandbox-e2e   # Go Script, gos 85adf96 or later
../alinux/scripts/gos.sh scripts/try-vm.gos new DISK_FOLDER                # try it by hand in a window
```

Both build scripts take alinux's options (`--distro FILE`, `--packages DIR`, `--version`,
`--arch-date`), so a distribution whose `parent` is `blinux` builds through them, as
clinux does. alinux's VM tests cover the two system copies, encryption, power cuts and
going back (`qemu-generation-e2e.gos --encrypt --harden`).

## License

[The Free License](license).
