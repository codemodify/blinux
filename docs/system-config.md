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
- **A change that could cut you off reverses itself.** This covers network connections
  and the firewall. Confirm it within 60 seconds, or the old setting returns, even if
  the settings service stops meanwhile.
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
| `rpc/`, `cmd/system-configd/` | The root service and its socket |
| `open/`, `form/` | For interfaces: opening the settings, and forms drawn from descriptions |
| `cmd/system-config/`, `cmd/system-config-tui/` | The command line and the window |

Sound, disks and sandboxes belong to the logged-in user. They run in the interface's own
process, never as root, and their changes are numbered `u1`, `u2` and so on.

A new setting is added in `internal/linux/` only. Both interfaces then show it.

## Not there yet

Printers, Wi-Fi with a company login (802.1X), and operating systems other than Linux.
