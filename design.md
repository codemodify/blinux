# Baseline Linux design

Approved by the owner as the starting point, 2026-12-13. The code comes from a
prototype in the sibling repository `codalinux`.

**State:** steps 1 and 2 work in a virtual machine: install from a window without a
network, change settings, update, reject a bad update, go back. Nothing has run on a
physical machine yet. Bluetooth and sound are tested only against stand-ins. CodaLinux
is built on it through a definition file. Printing is tested
with a stand-in. Disk encryption and hibernation work in a virtual machine. Secure Boot
works in a virtual machine, with keys of the machine's own.

## Goals

1. A machine that is hard to break. A bad system update can always be undone.
2. The latest Arch Linux for the system.
3. Apps installed into sandboxes, also the latest from Arch.
4. One tool to configure the machine, without knowing its system files.
5. An easy installation.
6. Small and quick to install: only what a minimal robust system needs, like an
   advanced Arch Linux that anyone could put KDE on by hand (the owner, 2026-12-16).
   Sound, Bluetooth, removable disks, battery and brightness come with a desktop. Only
   English is built, besides C.UTF-8. Tools nothing in Baseline uses (Python, man
   pages, editors beyond nano) are left for the person to add.

The first version is for the owner and other developers. Simpler interfaces for
everyday users come later.

## Two projects

| | Baseline Linux | CodaLinux and other spinoffs |
|---|---|---|
| Provides | A complete OS, used from a terminal | A desktop experience on top |
| System | Install, boot, update, go back | Extra packages and defaults |
| Apps | Sandboxes | App store, ready-made choices |
| Settings | Engine, command line, terminal UI | Graphical and web UIs |
| Installer | Engine, command line, terminal UI | Graphical UI |
| Desktop | None | Window manager, shell, tools, apps |

Baseline works alone and never names a spinoff or a desktop. A spinoff is one
[definition file](distro-format.md) plus its own packages. A small test spinoff
keeps this true.

## System updates

The disk holds two complete systems and a separate data area. The running system is
read-only. An update:

1. downloads the current Arch packages and shows the changes;
2. builds a new system in the copy that is not in use;
3. starts an exact copy of it in a virtual machine and checks it;
4. tries it once, at the next restart the user chooses;
5. keeps it if the checks pass, and otherwise returns to the old system.

If Arch is broken on a given day, the machine stays on its working system.

A machine without virtualization skips step 3, with a notice. Steps 4 and 5 still
protect it.

### Going back

Automatic checks catch a system that does not start properly. They miss faults such
as broken suspend or unreliable Wi-Fi. The user needs one command to return to the
previous system after an update was accepted: `baseline-update back`.

- Going back keeps homes, apps and machine settings.
- The rejected set of package versions is not offered again until something in it
  changes.
- One earlier system is kept, so this goes back one step.
- Data that system services wrote to `/var` since the update is not carried back.
  The command says so before it continues.

### Extra system software

Some software cannot run in a sandbox: graphics drivers, VPNs, printer drivers. The
user keeps a list of extra Arch packages in `/etc/baseline/extra-packages.txt`. Each update builds them into the new
system, with the same checks and the same way back.

### Our own software

Arch does not carry Baseline's or a spinoff's programs. Each project publishes them
as signed packages at a download address. An update takes them together with the
Arch packages. Until real machines exist, a local folder serves this purpose.

Our programs should avoid linking to Arch libraries, so that an Arch change cannot
break them. The sandbox tool links to pacman's library today and should stop.

## Disk

| Part | Default size | Holds |
|---|---|---|
| Boot | 1 GiB | Boot loader and kernels |
| System A and B | 12 GiB each | One complete system each |
| Data | Remainder | Homes, settings, sandboxes, downloads |

**Encryption** is a question of the installer, answered yes unless the person says no.
It covers the data part (LUKS2). The two systems hold nothing private and stay readable,
so a bad update can be detected and undone before anyone types a password. The early
boot asks for the disk password, with the keyboard layout stored in the lock itself. It
begins as the user's password and is changed separately.

**Secure Boot** uses keys of the machine's own, never a vendor's. The installer makes
them in the data part (so an encrypted disk keeps them locked too) and signs the boot
loader with them. Each new system also gets a unified kernel image, its kernel, early
boot and command line in one file, signed with them. Firmware in setup mode is given the
keys at the end of the installation, with Microsoft's, which the firmware of most graphics
cards needs; from the next start it runs only what this machine signed. Otherwise the
machine starts as before, and `baseline-update secure-boot enroll` gives them later, once
the firmware's own keys are cleared. The installer image is not signed: it starts with
Secure Boot off, or in setup mode.

**Hibernation** is a switch in the settings. It reserves a file in the data part as big
as the memory, so the saved programs are as protected as the files are. The early boot
continues them before any partition is mounted. A waiting update keeps its turn.

Some of the layout serves what is hard to add to an installed machine:

- Password hashes live only in the data part, never in the system copies.
- A trial start uses the same kernel command line as an accepted system, because
  the signed image holds that line.
- The data part is formatted for per-sandbox disk limits, which may ship later.

## Sandboxed apps

An environment holds one or more apps with private data. Apps cannot change their
own installed files or reach the user's files without permission.

**Access is asked once, at installation.** For Firefox: internet, screen, sound and
the Downloads folder. The user approves the whole list in one step and can change
it later.

Arch packages do not say what access an app needs. Baseline therefore keeps small
profiles for common apps. For an app without a profile, it proposes access from what
the package contains. A graphical app, for example, is offered the screen. Nothing
is granted without approval.

Other changes to the prototype:

- Installed apps appear in the desktop's launcher.
- Graphics acceleration works. Today the permission omits files that drivers need.
- Memory and processor limits can be changed. Today memory is fixed at 2 GB.
- A network change no longer disconnects running apps.

## system-config

A user states what they want, such as "join this Wi-Fi network". The tool knows how
to do it on this machine.

```
command line    terminal UI    graphical and web UIs (spinoffs)
        \            |            /
              settings engine
                     |
      a part for each operating system or desktop
```

- **One description of every setting.** The engine describes each field, its limits
  and its help text. All interfaces draw from that. The prototype builds each page
  by hand in each interface.
- **Portable by design.** Settings never mention systemd, file paths or Linux. The
  Linux part is written now. FreeBSD and others are not started until Linux works
  well. The tool does not depend on the rest of Baseline.
- **It owns every setting**, screens, mouse and keyboard included. A spinoff adds
  interfaces, not settings of its own. The window manager is reached through a small
  adapter, so another one needs only another adapter.
- **Two services.** One runs as root for the machine. One runs as each user, for what is
  theirs: screens, mouse, sound, sandboxes. Every interface talks to both as if they
  were one.
- **It reports as well as sets:** what the machine is made of, and each change as it
  happens, whoever made it.
- **Undo.** Each change can be reversed. A network change reverts by itself unless
  the user confirms it.
- **Export and import.** A machine's setup can be saved and applied to another.
  Passwords and keys are left out.
- **Hand edits are respected.** If someone changed a system file directly, the tool
  shows that and asks before replacing it.
- **Safe access.** Only a fixed list of operations runs as root, and each needs
  administrator approval.

First areas: network, users, time, language, disks, power, sound, Bluetooth,
printers, firewall and services. Sound, Bluetooth, removable disks and printers show
only where a desktop or the person has installed what they need. It is also the front for system updates, extra
system software and sandboxes.

Anything outside these areas is added by need. It is not a generic file editor.

## Installer

One engine with a command line and a terminal UI. It works without a network. It
asks for the disk, the user, the language and whether to encrypt, and shows what
will be erased before doing anything. Spinoffs may add a graphical UI. Interfaces
share the approach used by system-config.

## The CodaLinux desktop

The desktop is designed in the CodaLinux repository. Its direction affects Baseline
only through the settings part described above.

- **Window behavior is ours, in Go:** layouts, shortcuts, focus, decorations, shell.
- **It is written from scratch**, straight to the graphics card, with no other compositor
  underneath (the owner, 2026-12-14). The owner's `worldr` project is the example for
  that part. The plan is in CodaLinux, `docs/window-manager.md`.
- **Blur and similar effects are required** (the owner, 2026-12-13).
- A restart of our window manager should not close the user's apps.
- It replaced Hyprland in CodaLinux on 2026-12-15. Baseline's system-config still drives
  Hyprland for anyone who installs it on Baseline.

## Order of work

| Step | Done when |
|---|---|
| 1. Baseline alone | In a VM, with no manual steps: install, update, reject a bad update, go back |
| 2. Settings and installer | A terminal user can set up and run the machine without editing a system file |
| 3. CodaLinux with Hyprland | The owner uses it every day on a real machine |
| 4. Window manager in Go | It replaces Hyprland on that machine |

The app sandbox changes belong to step 3, when desktop apps are first used daily.
Window manager experiments can start earlier but must not delay steps 1 to 3.

Prototype installations are not migrated.
