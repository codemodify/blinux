# system-config

`system-config` shows and changes a machine's settings, so that nobody has to edit a
system file. `system-config-tui` is the same in a window in the terminal.

```sh
system-config                                   # the areas
system-config show network                      # what is set now
system-config choices language keyboard         # what a setting accepts
system-config set time zone=Europe/Lisbon
system-config do network/wifi/Home join         # asks for the password
system-config history                           # every change, newest first
system-config undo                              # reverse the newest one
system-config export setup.json                 # without passwords
system-config import setup.json
```

`system-config --help` lists the rest. `--json` is for scripts.

## What to expect

- **Anyone can look. A change needs an administrator**, whose password is asked for.
  After three wrong passwords the account is locked for ten minutes, as with `sudo`.
- **A change that could cut you off reverses itself.** This covers network connections,
  the firewall and screens. Confirm it within 60 seconds (20 for screens), or the old
  setting returns, even if the interface is gone or the settings service stops meanwhile.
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
| `internal/polkit/` | Administrator approval |
| `rpc/`, `cmd/system-configd/` | The two services and their sockets |
| `open/`, `form/` | For interfaces: opening the settings, and forms drawn from descriptions |
| `cmd/system-config/`, `cmd/system-config-tui/` | The command line and the window |

Screens, mouse, sound, disks and sandboxes belong to the logged-in user. A second service,
`system-configd user`, runs as that user from login on and answers nobody else. Their
changes are numbered `u1`, `u2` and so on. Without that service, as for root, the
interface does the work itself.

Screens and the mouse are set through the window manager. `internal/linux/desktop.go` says
what one must offer; `hyprland.go` does it for Hyprland. These two areas are only there
where a window manager is installed, and only answer while it runs. Its own settings file
must load what was set, with the line given in `hyprland.go`.

A new setting is added in `internal/linux/` only. Both interfaces then show it.

## Not there yet

Printers, Wi-Fi with a company login (802.1X), and operating systems other than Linux.
