# Spinoff definition file

Draft, 2026-12-13. See [design.md](design.md).

A spinoff keeps one `distro.json` at the root of its repository. Baseline uses it to
build the installer image and to update installed machines.

```json
{
  "format": 1,
  "id": "codalinux",
  "name": "CodaLinux",
  "packages": ["codalinux-desktop"],
  "source": {
    "url": "https://packages.example.org/codalinux",
    "key": "keys/codalinux.asc"
  },
  "start": "graphical",
  "disk": { "system_gib": 12 },
  "defaults": { "hostname": "coda", "language": "en_US.UTF-8" }
}
```

The web address is a placeholder.

| Field | Required | Meaning |
|---|---|---|
| `format` | Yes | Version of this format. Currently 1. |
| `id` | Yes | Lowercase letters, digits and hyphens |
| `name` | Yes | Name shown to users |
| `packages` | Yes | Packages added to Baseline's own. May be empty. |
| `source` | No | Address and public key of the spinoff's signed packages |
| `start` | No | `terminal` (default) or `graphical` |
| `disk.system_gib` | No | Size of each system copy. Default 12. |
| `defaults` | No | Starting values for a new installation. Updates never reapply them. |

Rules:

- An unknown field is an error.
- A package comes from Arch, Baseline or the spinoff's source. The same name in two
  of them is an error.
- A spinoff cannot remove a Baseline package.
- The file holds no scripts and no secrets.

A spinoff's packages may also provide:

| Path | Purpose |
|---|---|
| `/usr/lib/baseline/health.d/` | Extra checks for a new system, such as "the desktop started" |
| `/usr/lib/baseline/settings.d/` | Desktop settings for system-config |
| `/usr/lib/baseline/apps.d/` | Access profiles for apps |

The smallest valid file:

```json
{ "format": 1, "id": "testdistro", "name": "Test Distro", "packages": [] }
```
