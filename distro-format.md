# Spinoff definition file

See [design.md](design.md). `tests/distro/` is a small example.

```sh
scripts/build-iso.sh --distro distro.json --packages DIR   # DIR: the spinoff's built packages
```

The build makes one more package, named after `id`. It holds this file and depends on
`blinux` and on `packages`. An installed system is that package with all it depends on,
so an update also brings a changed definition.

A spinoff keeps one `distro.json` at the root of its repository. blinux uses it to
build the installer image and to update installed machines.

```json
{
  "format": 1,
  "id": "codalinux",
  "name": "CodaLinux",
  "packages": ["codalinux-desktop"],
  "start": "graphical",
  "disk": { "system_gib": 12 },
  "defaults": { "hostname": "coda", "language": "en_US.UTF-8" }
}
```

| Field | Required | Meaning |
|---|---|---|
| `format` | Yes | Version of this format. Currently 1. |
| `id` | Yes | Lowercase letters, digits and hyphens |
| `name` | Yes | Name shown to users |
| `packages` | Yes | Packages added to blinux's own. May be empty. |
| `source.url` | With `source` | The update channel: the http or https address of the signed repository that `scripts/build-packages.sh` makes (its `build/repository`, published as it is). Updates take blinux's and the spinoff's packages from there. Without `source`, they take them from the copy the installer left on the machine. |
| `source.key` | With `source` | Fingerprint of the key that signs the channel (`scripts/build-packages.sh --print-key`). The build refuses another. |
| `start` | No | `terminal` (default) or `graphical` |
| `installer.packages` | With `installer` | Packages the spinoff's own installer needs on the installer image. Machines do not get them. |
| `installer.command` | With `installer` | Program the image's first console runs in place of the terminal installer: a name, or a path in `/usr/bin` or `/usr/lib`. If it fails, the terminal installer starts. |
| `disk.system_gib` | No | Size of each system copy. Default 12. |
| `defaults` | No | Starting values for a new installation: `hostname`, `language`, and the first `user` and `password` that the installer's form starts with (the person may change them). The language is one that blinux builds into every system: for now only `en_US.UTF-8`, besides `C.UTF-8`. Updates never reapply them. |

Rules:

- An unknown field is an error.
- A spinoff's own package cannot have the name of an Arch or blinux package.
- A spinoff cannot remove a blinux package.
- The file holds no scripts and no secrets.
- An own installer asks what `system-install` needs and runs it. A Go one can share
  `installer/install` with the terminal installer: the questions, their checks, and the
  machine they are carried out on.

A spinoff's packages may also provide:

| Path | Purpose |
|---|---|
| `/usr/lib/system-update/health.d/` | Extra checks for a new system, such as "the desktop started" |
| `/usr/lib/system-config/settings.d/` | Desktop settings for system-config |
| `/usr/share/system-sandbox/apps.d/` | Access profiles for apps |

The smallest valid file:

```json
{ "format": 1, "id": "testdistro", "name": "Test Distro", "packages": [] }
```
