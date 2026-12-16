# system-config

`system-config` shows and changes a machine's settings, so that nobody has to edit a
system file. `system-config-tui` is the same in a window in the terminal.

```sh
system-config                                   # the areas
system-config show network                      # what is set now
system-config choices language keyboard         # what a setting accepts
system-config set time zone=Europe/Lisbon
system-config do network/wifi/Home join         # asks for the password
system-config show hardware                     # what the machine is made of
system-config watch network                     # now, and each change from here on
system-config history                           # every change, newest first
system-config undo                              # reverse the newest one
system-config export setup.json                 # without passwords
system-config import setup.json
```

`system-config --help` lists the rest. `--json` is for scripts.

## What to expect

- **Anyone can look. A change needs an administrator** (a member of `wheel`), whose password is asked for. Making the machine sleep, restart or turn off needs only being at it.
  After three wrong passwords the account is locked for ten minutes, as with `sudo`.
- **A change that could cut you off reverses itself.** This covers network connections,
  the firewall, airplane mode and screens. Confirm it within 60 seconds (20 for screens), or the old
  setting returns, even if the interface is gone or the settings service stops meanwhile.
- **Open windows stay true.** A page follows what changes, whether another program, a
  key or a plugged-in device did it, usually within two seconds.
- **Hand edits are respected.** If someone edited the file behind a setting, the change
  is refused until you agree to replace it (`--replace`).
- **Some changes are final:** removing a user, changing a password, setting the clock,
  and creating or removing a sandbox. The history says so.
- **The firewall is on** in a new installation, and nothing is open.

## How it is built

| Folder | Contents |
|---|---|
| `settings/` | The words every part uses: area, section, record, field, action |
| `engine/` | Checks, history, undo, automatic reversal, export and import |
| `internal/linux/` | The only code that knows Linux, one file per area |
| `internal/approve/` | Who may change the machine: root; the person at the machine to make it sleep, restart or turn off; anyone else with an administrator's password, asked over the interface's own connection and checked with PAM. An approval holds for that program five minutes. No polkit. |
| `rpc/`, `cmd/system-configd/` | The two services and their sockets |
| `open/`, `form/` | For interfaces: opening the settings, and forms drawn from descriptions |
| `cmd/system-config/`, `cmd/system-config-tui/` | The command line and the window |

Screens, mouse, dark or light look, sound, disks and apps belong to the logged-in user. A second service,
`system-configd user`, runs as that user from login on and answers nobody else. Their
changes are numbered `u1`, `u2` and so on. Without that service, as for root, the
interface does the work itself.

Screens and the mouse are set through the window manager. `internal/linux/desktop.go` says
what one must offer. `direct.go` does it for one that takes settings itself, through the
socket `desktop-settings` in the session's folder, as CodaLinux's own does; what to say
there is written in that file. `hyprland.go` does it for Hyprland, whose own settings file
must load what was set, with the line given there. These two areas are only there where a
window manager is installed, and only answer while it runs.

When to lock and darken the screen is the desktop's own, told with the rest of its settings
over that socket. Under Hyprland it is done by hypridle. The distribution runs it as
`hypridle.service` with the rules from `~/.config/system-config/hypridle.conf`, or from
`/usr/share/system-config/hypridle.conf` where a person has set none.

An interface does not read an area again and again: it asks the service to `watch` one,
gets it as it is, and then each time it looks different. The service reads a watched area
once for all who watch it, every two seconds, or less often where reading is slow. Nothing
is read while nobody watches.

Printers are there where CUPS is installed. They are used over IPP, without drivers. Finding
them on the network is off at first, as it needs an opening in the firewall: port 5353,
only for what devices send to everyone on the network.

A new setting is added in `internal/linux/` only. Both interfaces then show it.

## Not there yet

Printers that need a driver, a recovery key for the encrypted disk, Wi-Fi with a company login (802.1X), and operating systems other than Linux.
