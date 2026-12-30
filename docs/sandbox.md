# system-sandbox

`system-sandbox` manages named environments containing Arch packages, official
ones and, when asked for by name, the AUR's. Each
name is a trust boundary: programs in the same environment share its software,
private files and explicit permissions. Create separate names when programs
should not trust one another. Management works from the terminal without blinux
Desktop, Commander, or worldR.

The current implementation replaces the old shell wrapper with a Go controller
using libalpm, bubblewrap, libseccomp, systemd user services, xdg-dbus-proxy and
rootless slirp4netns. See the selected [command contract](sandbox-command-contract.md).
This is a new implementation with bounded QEMU coverage, not a completed security
certification or a guarantee that every Arch package works in confinement.

## Apps

```bash
system-sandbox apps                  # apps with a ready-made profile
system-sandbox add chromium          # shows its access, asks once, installs
system-sandbox add gimp --access screen,graphics,pictures
system-sandbox add firefox --with sound,notifications
system-sandbox new tools --without screen,graphics,downloads
system-sandbox open firefox https://archlinux.org
```

`add` makes an environment with the app's name. A profile in
`/usr/share/system-sandbox/apps.d/NAME.json` (or `/etc/system-sandbox/apps.d`, which wins) lists its
packages, the access it was made for, names it may own on the session bus, and its limits.
Every sandbox, an app's or an empty one from `new`, starts with the same access: the
internet and the local network, the screen with graphics acceleration, sound, the
microphone, and the Downloads folder (the owner, 2026-12-17, choosing each).
Notifications, the other folders and this machine's own services start off. Sound
without the microphone plays and records nothing: the sandbox reaches the sound server
on a socket of its own that refuses recording (`sandbox/pipewire/system-sandbox-sound-only.conf`).
`--access LIST` gives only what it names (`none` for nothing), `--with LIST` the default
and what it names, `--without LIST` the default but what it names; `grant`, `revoke` and `network`, or
Settings, change it later. Letters and graphics drivers are added with the screen and
graphics.

Ready-made profiles: Celluloid, Chromium, Code, Firefox, GIMP, Inkscape, KeePassXC,
LibreOffice, Papers, Signal, Telegram and Thunderbird. Each was installed and opened in
a virtual machine. VLC is not among them: its window needs X11, which no sandbox gets.

An app with the screen follows the desktop's dark or light look. It may read the
portal's appearance settings, share the screen through the portal (a call, a recording:
the desktop asks nobody, and the pictures come from the portal, so no sound or camera
comes with them; Firefox and Chromium bring PipeWire's client for it), and own the bus name its launcher entry is named after
(`org.gnome.Papers`), never one of `org.freedesktop`. An app with GTK and a plain entry
name gets no bus unless its profile lists its name, since it would refuse to start.

Every environment that may use the screen has its apps in the desktop's launcher.
The entries are written anew after each change and removed with the environment.
They copy names, icons and file types from the package; every command in them runs in
the sandbox. `open` passes on a file only when its folder is shared with the app, and
reports a failed start as a notification.

### Apps that are part of the system

A profile with `"system": true` is for an app the system's own packages install, such
as a distribution's default apps. Its environment has no packages of its own: it runs
on the system's `/usr`, read-only, with its own home and only the access its profile
lists. It is updated with the system, so `update`, `install` and `clone` leave it alone.
Its launcher entries take the place of the package's, so every way of opening the app
(the menu, a file's default app) goes through the sandbox.

With `"default": true` too, every user gets it without being asked: at each login
`system-sandbox defaults` adds the ones whose packages are installed and that the
user does not have yet. `delete` takes it away until the next login. In Settings, Apps
shows such an app as part of the system, with the access it was given.

`limits NAME MEMORY [CPU TASKS]` changes what each start may use. Apps made with
`add` may use 75% of the machine's memory unless their profile says otherwise.

## Start and manage software

Run as your regular user in a login session with a systemd user manager:

```bash
system-sandbox new tools
system-sandbox install tools curl jq
system-sandbox run tools jq --version
system-sandbox shell tools
system-sandbox update tools
system-sandbox update --all
system-sandbox remove tools jq
system-sandbox clone tools experiment
system-sandbox del experiment
system-sandbox list
system-sandbox install-file tools ./app-1.0-1-x86_64.pkg.tar.zst
system-sandbox import tools ./project src
```

`install-file` installs package files that are not in Arch's repositories, with
what they need from Arch. It does not check who made them: the caller checks a
file's signature first, as clinux's first-login script does for App Katalog.
`import` copies a folder from outside into the sandbox's home, or into a folder
there; the sandbox only reads the original.

`add` and `install` also take packages that only the AUR has, as yay does. They
never reach the system. For each, system-sandbox shows what the AUR says of it
(maintainer, votes, last change, out of date or not) and its recipe (PKGBUILD),
with those of the AUR packages it needs, and asks once. It then makes a sandbox for
the build (`aur-build-…`, with the internet and nothing of yours), builds them
there with makepkg, each after what it needs, and deletes it. Only the packages
built go into the sandbox that asked, with what they need from Arch. The sandbox
remembers which packages came from the AUR and their versions; `update` builds them
again when the AUR has newer. The AUR is anyone's: read the recipe before saying yes.

```
system-sandbox add claude-desktop
system-sandbox install tools yay-bin
```

`new` creates Bash and essential command-line tools, not the complete Arch `base`
package set. `install` includes a coherent full upgrade against the official
`core`/`extra` repositories. The displayed plan includes added/upgraded/removed
packages, versions, download size and installed-size change. Existing software
must also fit in a separate candidate generation. Review and confirm before the
transaction proceeds. `update --all` reports each environment separately.

The controller resolves dependencies through libalpm, freezes the reviewed plan,
downloads and checks required package signatures with a private copy of the
host's public Arch keyring, then installs into an isolated, offline candidate.
Package scripts do not see the live private home/data, host home or host service
sockets. Transaction or hook errors reject the candidate. A Bash/essential-command
smoke check runs before activation; that does not prove every installed app works.

Software and generation directories are flushed before atomic metadata
publication. The current and previous software generations are retained; older
software generations are cleaned after successful activation. Application data is
separate. There is no user-facing software rollback command yet, and a previous
software generation is not a rollback of application data.

`remove` cleans dependency packages made unneeded by the requested removal,
retains explicitly installed packages and declared optional dependencies still
referenced by remaining packages, and protects the minimal runtime. Custom
scripts may depend on packages without declaring that dependency, so review the
complete removal plan. Private user data/settings remain after package removal.
`del` instead confirms deletion of all internal software, data, configuration and
credentials. External granted folders are never deleted.

Global `--yes` explicitly approves displayed transaction and shutdown plans for
automation. Place global options before the command. A noninteractive clone also
requires an explicit grant-copy choice:

```bash
system-sandbox --yes --no-copy-grants clone tools experiment
system-sandbox --yes --copy-grants clone tools trusted-copy
```

Clones copy internal software, configuration, data and credentials independently.
Copied external grants still refer to the same host folders; those folders are
not copied. Declining copied grants gives the clone the default access.

## Permissions

Programs start with the access their sandbox was given (the default above, unless chosen),
with a private writable home and XDG state/cache,
read-only installed software, isolated process/IPC/network namespaces, a syscall
filter and no host-session bus. They run as UID/GID 1000 inside their namespace,
with no capabilities and `no_new_privs`. Shells have exactly the same permissions
as other programs in that environment.

```bash
system-sandbox permissions tools
system-sandbox network tools internet
system-sandbox network tools local
system-sandbox network tools host
system-sandbox network tools internet,local,host
system-sandbox network tools offline
system-sandbox grant tools folder /home/alice/Documents /mnt/documents
system-sandbox grant tools folder /home/alice/Exports /mnt/exports --write
system-sandbox revoke tools folder /mnt/documents
system-sandbox grant tools wayland
system-sandbox grant tools audio
system-sandbox grant tools gpu
system-sandbox grant tools notifications
system-sandbox revoke tools audio
```

Network permissions are independent and can be combined:

| Permission | Reachable destinations |
| --- | --- |
| `offline` | No external network transport. |
| `internet` | Public destinations, excluding connected local prefixes, private/link-local/reserved ranges, transport gateways and host interface addresses. |
| `local` | Local/private network destinations and connected interface prefixes, excluding host addresses unless `host` is also granted. |
| `host` | Host interface addresses and the slirp host gateway, including host loopback services through that gateway. |

DNS is available for networked modes through the confined transport's DNS
forwarder. IPv4 and IPv6 filtering is installed **inside the application's
network namespace** before its command is released. The host firewall is not
modified. No sandbox service ports are automatically published. When host interface
addresses change, the rules are replaced in one step and the app stays connected. If
that fails, the transport is disconnected while the app remains alive. This is address-based
network control, not remote identity verification: external proxies and router
hairpin forwarding cannot be comprehensively classified by destination address.

Each `run` has its own network namespace. Separate runs within one named sandbox
share private files and permissions, but not a localhost TCP stack. Launch a
server and its TCP clients under one `run`, or use a Unix socket in private home.

Folder grants require clean absolute directory paths, reject symlink sources,
and are read-only unless `--write` is explicit. Store, trust and privileged
runtime/system trees cannot be granted. Sources are opened without following
symlinks and passed by descriptor to bubblewrap. Permissions apply to all
programs in that named environment.

Wayland grants only the selected session socket; X11 is not exposed. Audio grants
the PulseAudio/PipeWire compatibility socket for playing only: its `sound-only`
socket, where pipewire-pulse refuses every recording stream. Microphone grants the
usual socket, which records (the microphone, and what other programs play) and plays. GPU grants only render nodes and the description of those cards in `/sys`, not
primary/KMS device nodes. Notifications
grants a filtered D-Bus proxy for `org.freedesktop.Notifications`, not an
unrestricted session or system bus. Without a sound service
or a graphics card, the app starts without it and its log says so. A missing screen
or protection tool stops the launch.

Desktop portals other than the appearance settings and screen sharing, trusted portal application identity, file-picker grants,
per-app sound permissions and worldR integration are not implemented. A Wayland
socket grant does not automatically provide those features.

## Attached and background programs

```bash
system-sandbox run tools COMMAND ARGUMENTS...
system-sandbox run --background tools COMMAND ARGUMENTS...
system-sandbox status tools
system-sandbox logs tools
system-sandbox logs tools --follow
system-sandbox stop tools
```

Normal `run` remains attached, preserves argument boundaries and propagates the
command's exit status. Background launch waits for namespace/protection setup
and reports immediate setup/command failures. It continues after the launching
terminal closes; persistence across logout follows the systemd user manager's
policy. It does not enable a boot service or change user lingering settings.

A systemd cgroup tracks descendants and limits each launch. The default is 2 GiB of
memory, 512 tasks and 200% CPU; see `limits`. Background output is kept in private logs, bounded
to 4 MiB per launch and the most recent 32 logs. Logs do not require access to the
system journal. Multiple concurrent launches have separate resource limits;
these are not an aggregate quota for an entire environment or user.

Delete, clone, software activation and permission changes require the affected
environment to be idle. The controller shows active units/processes and asks
before requesting SIGTERM. If programs remain after 15 seconds, the operation
aborts without force-killing them. Saving a permission change therefore never
claims revocation while an old managed process is still allowed to run.

## Example: PostgreSQL with a separate client

Pathname Unix sockets under private HOME work across runs of the same name.
This example keeps PostgreSQL offline and disables its TCP listener. Peer
credentials authenticate clients sharing the named environment's UID.

```bash
system-sandbox new database
system-sandbox install database postgresql
system-sandbox run database bash -c 'mkdir -p "$HOME/postgres-socket"; initdb -D "$HOME/postgres-data" --no-locale --encoding=UTF8 --auth-local=peer --auth-host=scram-sha-256'
system-sandbox run --background database postgres -D /home/sandbox/postgres-data -k /home/sandbox/postgres-socket -h ''
system-sandbox run database bash -c 'for attempt in $(seq 1 30); do pg_isready -h "$HOME/postgres-socket" && break; sleep 1; done; psql -h "$HOME/postgres-socket" -d postgres -c "SELECT 40+2"'
system-sandbox logs database
system-sandbox stop database
```

The database files remain for the next launch; run `initdb` only for a new data
directory. This server/client pattern was exercised in local QEMU. A later
`run database ... localhost` does **not** share the server's TCP namespace. Apps
requiring shared localhost or `/run` sockets need a shared runtime design in a
future iteration, or must run together under one managed `run` today.

## Storage, build and requirements

Fresh environments live under `~/.local/share/system-sandbox/NAME`:

```text
metadata.json             current/previous generation and saved permissions
generations/ID/root/      package-managed software and package database
data/home/                private HOME and XDG configuration/user data
data/state/               XDG_STATE_HOME
data/cache/               XDG_CACHE_HOME
logs/                     bounded supervised background output
```

Use `--store /absolute/private/directory` before the command for a different
location. The store must be owned by the current user with mode 0700, and its
path cannot traverse symlinks. On installed blinux, home/data belong on persistent
storage. A live ISO's RAM overlay is a poor location for large package trees;
use a disposable disk for tests. There are no automatic migrations or reads of
legacy `~/.blinux/sandbox` stores. Old `create`, `destroy`, `exec`, `--bind` and
`--no-home` interfaces are not aliases in this fresh-install implementation.

The host needs modern Linux with unprivileged user namespaces and cgroup v2,
working `newuidmap`/`newgidmap`, at least 65,536 nonoverlapping subordinate UIDs
and GIDs per user, a systemd user manager, bubblewrap, libalpm/pacman,
libseccomp, util-linux, xdg-dbus-proxy, nftables and slirp4netns. The core owns
these trusted management tools; app package installation never mutates the core.
The controller refuses sudo/root use. Public Arch trust and HTTPS mirrors must
be usable for package installation.

```bash
cd sandbox
go test ./...
cd ..
../alinux/scripts/gos.sh scripts/build-packages.gos
../alinux/scripts/gos.sh sandbox/tests/qemu-e2e.gos --iso build/out/blinux-*.iso
```

The `system-sandbox` package (packaging/PKGBUILD) holds
`/usr/lib/system-sandbox/system-sandbox` and the static `system-sandbox-init`
policy gate, plus `/usr/bin/system-sandbox`. Build headers
for libalpm/libseccomp and a C compiler are required. The controller links to the
core's libalpm ABI; a future core with a changed ABI must rebuild it and validate
startup before activation. The QEMU runner uses a newly created qcow2 disk,
provisions official packages inside the guest, and saves phase logs under `out/`.

Important remaining limits:

- Private writable data and package candidates currently have no enforced disk
  or inode quotas. A sandbox can fill shared persistent storage. Generation and
  log retention bounds reduce growth but do not solve this security/reliability
  issue. Check available space; do not treat this as a disk-exhaustion boundary.
- Package candidates need temporary space in addition to current/previous
  generations. Launch control records are retained under `.work`; SIGKILL or
  power loss can also leave unpublished candidates there. Automatic stale-work
  cleanup/recovery is not implemented.
- Persistent writable paths are private HOME and XDG state/cache. Software that
  requires a writable system `/etc`, `/usr` or arbitrary `/var/lib` service path
  needs explicit application configuration/support; installing its package does
  not make a conventional host daemon layout work automatically.
- Filesystem changes made by applications, including database migrations, are
  not transactionally rolled back with software. Package-defined services are
  not started automatically. GUI/browser compatibility and physical hardware
  device behavior need further coverage.
- The runtime shares the host kernel. Seccomp blocks selected dangerous calls
  and terminal injection, but is not a complete per-application syscall allowlist.
  Nested user namespaces remain available for application-internal sandboxing.
