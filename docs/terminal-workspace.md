# The Terminal Workspace: the plan (2026-12-26)

clinux is the graphical workspace. blinux gets its text twin: a full place to
work in, on the bare console and over SSH, with no graphics stack. **Terminal
only** (the owner, 2026-12-26): no browser, no speech or braille.
The owner chose the shape on 2026-12-26: **a workspace daemon, the suite's own
model applied to text** (shape C of the research). Which features go in is the
owner's pick from the feature report, merged in
[terminal-workspace-features.md](terminal-workspace-features.md); this file is the
frame they go into.

The owner's picks also change the window model: the workspace is a text desktop,
with tiling **and** overlapping windows, a taskbar and dock, and menus (allowed
in text, though not in clinux's graphics).

## The idea in one picture

| clinux (graphics) | blinux (text) |
|---|---|
| the window manager owns the windows | the workspace daemon owns workspaces, panes and layouts |
| each app's GUI draws its window | each app's TUI draws in its pane |
| the panel: launcher, clock, tray | the bar: workspaces, clock, battery, network, notices |
| coda-lock: login and lock | the plain text login stays; the workspace starts on demand, for a user who turns it on; its own lock screen |
| Settings (system-config's GUI) | system-config's text UI for the system; the workspace's own settings page for itself |
| the screen through the GPU | the console, SSH (with a fast protocol of our own) and a clinux window: three ways in, one workspace |

## The parts

| part | what | where |
|---|---|---|
| `terminald` | already there and unchanged: the user's sessions, each a program in a pseudo-terminal, kept when nothing is attached | the terminal repo |
| `terminal-workspace-environmentd` | per user: workspaces (one per project or task), each a layout of panes; a pane shows a terminald session. Saves layouts to disk, so a reboot brings the workspaces back with their programs started again. Hosts the bar, notices, the palette's list of actions | blinux |
| `terminal-workspace-environment` | the screen: draws the bar, the panes, the palette, the home screen. A terminal-ui program, so it runs anywhere terminal-ui runs | blinux |
| ways in | the console (first the kernel's, later our own), `ssh host` (terminal-ui-serve-ssh, or `ssh host` then one command, later with our own fast protocol) and a clinux Terminal window | blinux |

### How an app lives in a pane
Every pane is a pseudo-terminal: the suite's TUIs (commander-tui, mail, chat,
music, App Katalog, system-config) and any other program (htop, vim, lazygit)
run the same way. terminal/vt is the one emulator in between, already built
for this. No new drawing protocol.

What a pane alone cannot give comes through a small, opt-in socket the
workspace offers to the programs in it (its path in an environment variable):

- an app adds its actions to the palette ("new mail", "next song");
- an app sends a notice to the bar;
- an app asks the workspace to open something in another pane (the plumber:
  a file path, `file.go:42`, a link);
- a tile for the home screen (unread mail, now playing, updates).

A program that does not know the socket still works; it just has no palette
entries or tiles.

### Status and settings come from the owners
The bar reads battery, network, sound and updates from system-config and
system-update, the same as clinux's panel. Nothing is duplicated; nothing
new owns a setting. The workspace's own settings (keys, theme, layouts) are
on its own settings page (the owner, 2026-12-26), not in system-config.

## Steps

Each step ends tested in a VM, as everything else is.

1. **The frame on the kernel console.** The plain login stays; a user who
   turns the workspace on gets it after logging in (not a bare shell). Workspaces, splits and tabs on
   terminald, the bar, key hints on the bottom line, the palette, a
   project picker, a floating scratch pane, layouts as small text files.
   Windows tile and float (overlap). Keys: F-keys only, no prefix (the owner, 2026-12-26), so every other key
   stays the program's.
2. **Apps.** A launcher over the installed TUIs (desktop entries that say
   they run in a terminal), system-config's text UI as the control panel,
   App Katalog's TUI, the home screen with tiles, notices. The blinux image
   ships only the console, the workspace and the Terminal; every app comes
   from App Katalog.
3. **Anywhere.** The same workspace over SSH (attach from any machine,
   leave, come back) and in a clinux Terminal window. One clipboard through OSC 52.
   "Sharing" is the user's own: logging in over SSH and joining the
   workspace already running (the owner, 2026-12-26); there is no sharing
   with other people.
4. **Our own console.** In place of the kernel's: a Go console on the
   graphics card (DRM/KMS, as clinux's window manager talks to it), with
   real fonts, true colour, pictures (kitty's protocol and sixel, which
   terminal/vt already carries out), the mouse, and keymaps from
   system-config. The workspace's lock screen on it; the login stays the
   plain text one.
5. **Polish.** One theme with clinux, and the rest of the picked features
   (see "Step 5" below).

## Where step 1 stands (2026-12-26, overnight)

Built in `workspace/` (its own Go module), committed locally:

| part | what |
|---|---|
| `wsapi` | the contract: State (workspaces, windows, layouts), 18 calls, generated stub |
| `layout` | the geometry: main and stack, columns, rows, grid, tiles sharing their borders; floating windows kept on the desk; zoom |
| `layoutfile` | layout files: one workspace, its windows, their folders and what runs in them, as small text (`terminal-workspace-environment --help-layout`) |
| `internal/projects` | the projects (opened before, and found under the home folder: a git repository or a `.terminal-workspace` file), the project files said yes to, the saved layouts |
| `internal/model` | the daemon's desk: each window a terminald session; a session that ends takes its window; after a reboot or logout each window gets its program again in its folder |
| `cmd/terminal-workspace-environmentd` | the daemon: the desk served on the user's socket, saved in ~/.data/terminal-workspace-environment/desk.json |
| `cmd/terminal-workspace-environment` | the screen: menus, workspaces and a taskbar on the top line, the desk, the F-keys on the bottom line |

Checked: unit tests (with -race) on the model, the layouts and the screen
(the screen on a terminal in memory over a fake terminald); vet on linux,
windows, darwin and freebsd; and `scripts/qemu-workspace-test.gos`, which
logs in on a real kernel console (tty3 of the alinux installer image),
starts the workspace and drives it by its keys: first window,
typing, layouts, zoom, floating and moved by keys, scratch, menus, palette, a
second workspace, leaving with programs running and coming back to the same
desk, the daemon killed and back with the same desk, and the workspace at
login (26 pictures). It passes.

The keys:

| key | does | Shift+key | does |
|---|---|---|---|
| F1 | command palette | Shift+F1 | list the keys |
| F2 | new window | Shift+F2 | new workspace |
| F3 / F4 | previous / next window | Shift+F3 / F4 | move the window back / forward |
| F5 | next layout | Shift+F5 | move and size the window with the arrows |
| F6 | float or tile | Shift+F6 | minimise |
| F7 | zoom | Shift+F7 | rename the window |
| F8 | close the window (asks if a program runs) | Shift+F8 | leave (the windows run on) |
| F9 | menus | | |
| F10 | scratch window, shown and hidden | | |
| F11 / F12 | previous / next workspace | | |

The kernel console sends Shift+F1..F8 as F13..F20, which terminal-ui gives as
Shift+F1..F8 there (R1019), and nothing for Shift+F9..F12, so those stay
unused until our own console (step 4). The
mouse: a click focuses, a floating window's top border drags it, its bottom
right corner sizes it, the top bar's workspaces and windows are clickable
(where the terminal reports the mouse; the bare kernel console does not).

Starting at login: `terminal-workspace-environment --at-login on` (per user;
the hook workspace/packaging/terminal-workspace-environment.sh goes in
/etc/profile.d, and only acts on a text console); checked in the VM test too,
logging out and in again, and Shift+F8 leaving to the shell under it.

The packages (2026-12-26, blinux 98ae537, clinux b1368cc): blinux builds
`terminald` (terminald, terminal-tui, its user unit) from the Terminal's
commit in packaging/terminal.commit, and `terminal-workspace-environment`
(the screen, the daemon and its user unit, the login hook); the `blinux`
package depends on both, so every image has them. clinux's `terminal`
package is the window only, depends on `terminald`, and is built from the
same commit. Checked by clinux's plain desktop test on 0.1.416 (the
Terminal's sessions kept when the window closes and after terminald is
killed).

Added the same evening, finishing step 1:

- **The project picker** (Workspace ▸ Open a project, or F1): the projects
  opened before, the last first, then those found under the home folder (five
  folders deep; hidden folders, node_modules and the like left out), filtered
  as you type, and "Another folder…" for any folder. A project opens in a
  workspace of its own, named after it, or shows the one open for it.
- **Layouts as text files.** A project's own `.terminal-workspace` file opens
  its windows (name, layout, zoom, focus; for each window its folder, a line
  typed in its shell, or a program in place of the shell, floating, minimised).
  It runs nothing until the user says yes, after seeing what it starts; the
  yes is kept with the file's hash, so a changed file asks again (B14). "Save
  the layout" writes a workspace into its project's file or as a layout of the
  user's (~/.config/terminal-workspace-environment/layouts/NAME.layout), and
  "Open a saved layout" opens one in a new workspace. Saved windows start in
  the folder their program started in (terminald knows no later one).
- **Shared borders:** tiles side by side share one line, joined with ├ ┬ ┼ ┴ ┤
  by terminal-ui; the focused tile draws last, so its border shows whole.
- Fixed on the way: Tab and Shift+Tab moved nowhere in the workspace's dialogs
  (the workspace gives Tab to the programs), so a busy window's "Close the
  window" could not be reached; they move between a dialog's buttons again, and
  still reach the program in a window.

Checked: unit tests with -race (the layout format, the projects and their
yeses, opening and saving layouts, the picker driven by its keys on the
screen), vet on linux, windows, darwin and freebsd, and the console VM test,
now 31 pictures: a project found under ~/src, its layout asked about (Shift+Tab
to "Run them") and run in its folder, saved as a layout of the user's and
opened again, and the tiles sharing their borders on the kernel console.

## Step 2 (started 2026-12-26 evening)

- **The launcher** (Window ▸ Open an app, or F1): every app whose desktop entry
  says it runs in a terminal (Terminal=true, which App Katalog writes for each
  text app it installs), and Settings (system-config-tui) and App Katalog
  (appkatalog-tui) where installed, filtered as you type; the app opens in a
  window of its own, its program in place of the shell. The entries are read by
  the workspace's own internal/apps, a small stand-in for the framework's R810
  (system-apps), which clinux's shell needs too. Checked in the console VM test
  (33 pictures: a test entry and Settings listed, the entry opened).

- **The programs' channel** (opt-in, on the daemon's socket, wsapi.Programs):
  each window's program gets TERMINAL_WORKSPACE (the daemon's address) and
  TERMINAL_WORKSPACE_WINDOW (its window) in its environment, through terminald's
  new OpenRequest.Env (terminal 13f7db9; blinux pins the Terminal's dev,
  ae21cc1 and later, where branch workspace-env was merged; the owner, 2026-12-27). With them a program adds its own actions to
  the command palette (named after its window; chosen, the program is told
  through the state workspace.chosen), sends a notice (shown at once as a
  toast naming its window, kept in Help ▸ Notices, the last 50), and opens a
  window beside its own. Go programs use the small client wsprog
  (FromEnv, SetActions, Notify, OpenBeside); a shell script uses
  `terminal-workspace-environment --notify TEXT [--level success]`. Checked:
  unit tests (the model; wsprog against a daemon served on a real socket; the
  screen listing and running an action, showing a notice) and the console VM
  test (35 pictures: the window's ID in a shell's environment, a script's
  notice shown and listed).

- **The machine on the top bar**, left of the clock: the battery ("battery 87%
  charging"), the network ("wifi home", "wired", "offline"), the sound ("volume
  40%", "muted") and a system update ("update ready", "updating"), each shown
  only when there is something to say. The workspace owns none of it: it follows
  system-config (`system-config --json watch` of power/batteries, network,
  sound/outputs and updates/system), as clinux's panel shows the same facts; with
  no system-config, or its machine service not running, the bar shows nothing of
  it and the watch is tried again later. Checked: unit tests (each word from
  system-config's JSON; a stand-in system-config followed through a change) and
  the console VM test ("wired" on the bar; the test starts system-configd as an
  installed system runs it, which the live installer does not).

- **The home screen** (Workspace ▸ Home, or a workspace with no window on its
  desk): tiles in place of the windows. This machine (the date and the bar's
  words), Notices (the last five), Workspaces (each one's windows), on an empty
  desk the keys to start with, then a tile of each program that asks for one:
  a title and up to six lines, kept by the daemon (wsapi.Programs.SetTile,
  wsapi 1.3.0) and gone with its window. Go programs call wsprog's SetTile;
  a script runs `terminal-workspace-environment --tile TITLE [LINE...]`
  (`--tile ''` takes it away). Arrows choose a tile; Enter on a program's tile
  brings its window back, on Notices lists them; Escape shows the windows
  again. Checked: unit tests (the model's tiles set, checked and gone with the
  window; wsprog's tile through a real socket; the screen showing a tile,
  Enter focusing its window, Escape) and the console VM test (36 pictures: a
  script's tile on the home screen, the empty workspace's home screen, Escape
  back to the windows).

With the home screen, every point of step 2 is built.

- **The workspace's own settings page** (Workspace ▸ Settings; the owner's
  pick C9: one page, applied at once, hand edits applied live, the colours'
  editor). On it:
  - the start at login (the at-login file packaging's profile script reads);
  - the colours: the terminal's own, dark or light, an accent with the
    terminal's own, the borders' lines, and "Edit the file…", which opens
    the colours' file in $VISUAL or $EDITOR in a window. The file is
    ~/.config/terminal-workspace-environment/theme, a terminal-ui theme as
    text; the page writes the lines above "# yours" and keeps the person's
    own after it. Each screen follows it with the framework's
    App.WatchTheme, so a save in the editor shows at once;
  - a new workspace's layout;
  - what the bars show (the machine, the clock, the F-keys' line);
  - the folders projects are looked for under.

  The last three are the daemon's: kept in settings.json beside the theme,
  served in the desk's state (wsapi.Settings, SetSettings, wsapi 1.4.0) so
  every screen shows them at once, and followed with vfs-watch, so a hand
  edit applies too (a removed file is the defaults).
  Checked: unit tests (the colours' file, the person's lines kept; the
  model's settings checked, kept once, used by a new workspace; the
  projects' folders changed live; the page setting the start at login, the
  colours, and the bars following) and the console VM test (39 pictures:
  the page, dark colours and back, the F-keys' line hidden by a hand edit
  of settings.json and back when it is removed).

Found on the way:
- wsprog could drop the first action chosen after a program connected:
  it took the first state it heard as old. SetActions now returns the
  count of the choices made so far, and only those above it are the
  program's (wsapi 1.4.0).
- terminal-ui's ParseTheme keeps the name "ansi" for a file whose base is
  dark or light and which names no theme: small, and not filed.

## Step 3 (started 2026-12-26 night)

The owner made it plain (2026-12-26): "sharing" means the user logging in
over SSH and joining their own workspace, already running; nobody else
joins, and there are no keys or guest logins to build. SSH itself is
system-config's (the remote shell); the workspace adds no network service.

- **Several screens of one desk.** The workspace on the console and over SSH
  (or in a Terminal window) at once: each screen is told the desk, and the
  one used last sizes the windows' sessions (wsapi.State.Active, Activate,
  wsapi 1.5.0; 1.6.0 adds the lock), as tmux's "latest" client. The others show the windows at
  its sizes, and their top bar says "sized by another screen"; typing or
  clicking on one makes it the one. Its views' sizes are held back by a
  wrapper of terminald's API in the screen (internal/screen/active.go), so
  the Terminal's attach package is unchanged. Checked: a screen test (two
  screens of 120 and 160 columns on one desk, the session sized by the one
  used last) and the console VM test (40 pictures: a second screen, 100 by
  30, started as the user's; the console says it is sized by it; Enter on
  the console takes the sizes back).

- **One clipboard (OSC 52).** A program's copy in a window reaches the
  workspace's clipboard (terminald passes the program's output on as it is;
  the view takes OSC 52), and the framework's clipboard sends it on to the
  terminal the workspace is in, over SSH too, where that terminal takes OSC
  52. On the kernel console, which has no clipboard, it stays the
  workspace's: Paste (F1) puts it in another window. Nothing to build:
  checked by a screen test.

## Step 4 (started 2026-12-26 night): our own console

terminal-workspace-console: the workspace on the graphics card in place of
the kernel's text console, for a user who turns it on; the plain login
stays the kernel's.

- **The screen.** A full-screen desktop-ui window on a window system of the
  console's own (platform.Register, a public API of desktop-ui): its frames,
  painted by the processor, go to the card through KMS (a dumb buffer per
  frame, an atomic flip). In the window, the Terminal's own view
  (desktop-ui-terminal) runs terminal-workspace-environment in a pty: real
  fonts, true colour, pictures (kitty, sixel), the same drawing as a
  Terminal window.
- **The seat.** logind lends the card and the mouse (TakeControl,
  TakeDevice), takes them back while another console is in front, and gives
  the text console back however the program ends.
- **The keys** come from the console's tty as before: the kernel's keymap,
  which system-config sets, turns them into text, and Alt+F-keys still
  switch consoles. They go to the program as typed.
- **The mouse** is read from its device (evdev) and given to the view,
  which reports it to the program as a terminal does.
- **Shared with clinux.** The card and seat code is clinux's display's
  (window-manager/internal/kms and seat), moved down into blinux's display
  module, which the console uses now and clinux's display will import in
  place of its copies: blinux is under clinux.
- **The console's key strings** (F1 to F5, Shift+F1 to Shift+F8 sent as F13
  to F20, Home, End) are turned into xterm's before the program gets them,
  since the view tells it TERM=xterm-256color (internal/console/keys.go).
- **First run (2026-12-27):** started from the plain shell on the VM's text
  console (virtio-vga), it takes the screen, shows the desk with the
  Terminal's font and colours, a command typed reaches a window's shell, and
  Shift+F8 leaves the workspace, ends the console and gives the text console
  back (console VM test, 43 pictures).
- **The mouse** checked in the VM: the pointer moved (QEMU's VMware mouse,
  absolute) over another window and a click focuses it; the pointer hides
  as typing starts. A relative mouse (evdev REL) is read the same way but
  is not in the VM (vmport gives the absolute one).
- **Another console in front and back** (Ctrl+Alt+F2, Ctrl+Alt+F3):
  logind takes the card while tty2's login is shown, and lends it back; the
  desk is shown again at once and the keys still reach the window (VM
  test, 46 pictures).
- **At login (2026-12-27):** the at-login file says what a login on a
  text console starts: "on" the workspace on the text console, "console"
  the workspace on the graphics card. The settings page's Start field
  offers Off, Text console and Graphics card;
  `terminal-workspace-environment --at-login console` sets it too. The
  profile script starts terminal-workspace-console then, and the text
  console's workspace where the console cannot start (it writes why to
  $XDG_RUNTIME_DIR/terminal-workspace-console.log). VM test: chosen, logged
  out, logged in again: the console's workspace; Shift+F8 leaves the plain
  shell.
- **The package:** terminal-workspace-console is in blinux's
  terminal-workspace-environment package; the package build copies the
  display module beside the workspace (scripts/layer).
- **The lock (2026-12-27):** Workspace ▸ Lock, or
  `terminal-workspace-environment --lock` from anywhere (a script, a
  logind hook), locks the desk in the daemon (State.Locked, wsapi 1.6.0).
  Every screen of it, the text console's, an SSH login's and the
  graphics card's alike, then shows the lock page alone: no command runs,
  no key or click reaches a window, Shift+F8 does not leave for the shell
  under it. The person's password, checked by PAM (the service
  terminal-workspace-environment, in /usr/lib/pam.d, auth and account of
  system-auth) on the screen it is typed on, opens it on all of them. It
  never locks where passwords cannot be checked. The daemon does not keep
  the lock past a restart (a new login is not locked); a screen still
  locked locks it again. Another console (Ctrl+Alt+F2) still needs its own
  login, and the screen is a process of the person's: killing it from
  another login of theirs ends it, as killing any lock does.
- **PAM, shared with clinux:** the password check is clinux-lock's, moved
  into blinux's display module (`display/pam`), which clinux-lock now
  uses too.
- **clinux's display on the display module:** window-manager imports
  blinux's display/kms and display/seat, its own copies gone; clinux's
  package build puts blinux's display in the window manager's go.work.
- **Pictures in windows wait for the framework:** the workspace's windows
  are terminal-ui-widgets' TerminalView, which keeps a program's kitty and
  sixel images (terminal/vt) but draws none. Filed as R1040 (goframework.io
  a49b53e); the console itself draws pictures, so they show once it is
  built.
- **Pictures in windows (2026-12-27):** R1040 built by the framework
  (terminal f7dcf6c, terminal-ui-widgets caaa474): the windows draw their
  programs' kitty and sixel pictures. VM test: a kitty PNG printed in a
  window on the console is on the screen (its pixels counted).
- **The mouse package** has tests of the devices' capabilities and of
  their events becoming reports (mouse, touchpad, tablet).

Step 4 is done.

The filtered lists (projects, layouts, apps) are the framework's picker,
widgets.OpenPicker (R1030, terminal-ui-widgets 97e98cd), adopted the same
evening in place of the workspace's own.

Found on the way: the alinux installer image prints its four-line welcome
in every login shell, so each window there starts four rows down; an
installed system does not. The framework's menus hide the underlined letter
of the selected row on the console, and the console's Shift+F-keys could be
folded by its input decoding: filed as R1018 and R1019, built by the
framework (terminal 25718fe, terminal-ui f0ad5c0, terminal-ui-widgets
34812c6) and adopted in blinux a6b2aae: Shift+F-keys bound once, the menus'
& back; checked on the console in the VM test (the selected row reads "New
window"). Both are closed in the ledger (goframework.io 4f4eec4).

## Step 5 (started 2026-12-27): polish

The picked features left after steps 1 to 4, in the order a daily user
would notice them (the owner, 2026-12-27: "once 4 is done go ahead with 5").

- **Windows that behave (C12, H2, A3).** A window's command runs under
  `terminal-workspace-environment --run`: when it fails, the window stays
  with its last screen and a line saying how it ended ("[failed: exit 3]",
  the title too), and Enter runs it again, q closes it; a layout's command
  stays when it ends well too. After a restart a command waits for Enter
  before running again, and a layout's typed line comes back at the prompt
  without its Enter: nothing runs twice unasked. A shell runs bare, so
  `exit` still closes its window. terminald is unchanged.
- **Window states (I1, I2 in part).** A program says what it is doing:
  `--status working|waiting|done|failed [words]` or wsprog's SetStatus
  (wsapi 1.8.0). The taskbar marks it (* working, ? waiting, + done,
  ! failed, in the state's colour); starting to wait for the person is a
  notice too. The runner sets them itself.
- **Go to anything (B13, C3).** Window ▸ Go to…: one list of the windows of
  every workspace (minimised ones too), the workspaces, the projects, the
  saved layouts, the apps and the commands; the apps, there and in the
  launcher, the most used first.
- **Find in a window (D3).** Window ▸ Find…: the framework's find in the
  scrollback (R928); Enter or Down the next match, Up the one before, C
  copies it, Escape ends.
- **Typing into every window (D6).** Window ▸ Type into every window: what
  is typed in the focused window goes to every window of the workspace
  until turned off; the top bar says so.
- **The F-keys to a window (D1 in part).** Window ▸ Give the F-keys to
  the window: for a program that uses them (Midnight Commander), every key
  is its program's until Shift+F8 takes them back; the menus are still a
  click away, and the top bar says so.
- **Snap and maximise (B4 in part).** Layout ▸ Maximise the window, Snap
  it left, right, top or bottom: the window floats over that part of the
  desk.
- **CPU and memory on the top bar (C1).** From goframework's
  system-metrics, every 3 seconds; a switch on the settings page.
- **The console's text size (E2).** The settings page's Console text (by
  the screen, or 14 to 40 pixels); the console follows the settings' file
  and changes at once. Kernel messages stay off the console's screen
  (E9): logind puts the console in graphics mode when it lends the card.
- **The composer (D7, G4 in part).** Window ▸ Compose…: several lines
  written in an editor (terminal-ui-text's TextArea), then sent as typed,
  each line ending with Enter, to the focused window or to every window of
  the workspace. What was not sent is kept for the next time.
- **Copies to pick from (D5).** What is copied from any window is kept
  (the latest 30, each once); Window ▸ Paste a copy… pastes the one picked
  into the focused window and makes it the clipboard's again. Kept only
  while the screen runs, never on disk: a copy may be a password.
- **A window's text saved, recorded, played (E10).** Window ▸ Save the
  text…: its scrollback and screen as plain text, wrapped lines joined, to
  a file in the home folder by default. Window ▸ Record the window (again
  stops it): what it shows from then on, starting from its screen as it
  is, goes to an asciicast (version 2) file, which other players read too;
  the top bar says while windows are recorded. Window ▸ Play a recording…
  plays one in a new window that stays when it ends (q closes it), and
  `terminal-workspace-environment --play FILE [--speed N]` in any terminal;
  long pauses are cut to two seconds.
- **Stacked windows (B7).** A fifth layout, Stacked (F5 reaches it, the
  Layout menu, the settings, layout files): the focused window takes the
  room and every other one shrinks to its title line, a click or F3/F4
  away. A shrunk window's program keeps its size. wsapi 1.9.0.
- **Pick from the screen (H9 in part).** Window ▸ Pick from the screen…:
  the links, paths (with their :line), and commit hashes on the focused
  window's screen, the latest first, found by typing; the one chosen is
  typed at the prompt and kept as a copy. Unicode input and diff are not
  done: diff is a program's job, and Unicode input waits with the input
  method (E12, decided no).
- **The plumber (G1).** Window ▸ Open from the screen…: the same list as
  Pick, but the one chosen opens in a new window as rules say: the user's
  first, a line each in `~/.config/terminal-workspace-environment/plumbing`
  (a pattern, then the command; `$file`, `$line`, `$0`..`$9`, `$editor`; a
  command "copy" only copies), then the workspace's own: a file in the
  editor ($VISUAL, $EDITOR, nano, vi) at its line, a folder with a shell in
  it, a link copied (no browser here). Paths are taken from the window's
  folder (its shell's OSC 7, else where it started). No shell runs a rule:
  each word is one argument.
- **The load as graphs (C8 in part).** The home screen's last tile: CPU and
  memory over the last 90 seconds as bars (▁ to █), from the readings the
  top bar already takes. The full system monitor is an app (H5, btop's
  kind), from App Katalog.
- **The side rail (B16).** Workspace ▸ Side rail (kept in the settings,
  Settings.ShowRail): left of the desk, the workspaces and their windows
  with their state marks, the focused window's git branch (read from the
  repository's HEAD, no git run), and the projects; a click shows,
  focuses or opens one.
- **Open a window by drawing it (B12).** A press where no window is and a
  drag draw a rectangle; let go, a floating window opens there (rio's
  way). One smaller than a floating window's least opens nothing.
- **Small tools (C11).** The clock is on the top bar; the calculator and
  the like are the suite's apps, from App Katalog (office-calculator has a
  text UI), opened from the launcher: nothing more to build here.
- **The desk from a shell (K1 in part).** `terminal-workspace-environment
  --do list | open [COMMAND] | focus | close | minimise | watch WINDOW | show
  WORKSPACE | new [NAME] | layout NAME | project NAME`: a script drives the
  desk as it runs, and every screen follows. A project's file is used only
  when the user said yes to it before. And hooks: an executable file in
  `~/.config/terminal-workspace-environment/hooks/` named window-opened,
  window-closed, window-state, window-marked, workspace-shown, locked or unlocked is run
  by the daemon as that happens, with WORKSPACE_EVENT, _WINDOW, _WORKSPACE,
  _COMMAND, _STATE, _TEXT and _MARK; one at a time, in order, at most a minute each
  (goframework's system-process stops its whole tree), their output in the
  logs' hooks.log. None until the user puts one there.
- **One theme with clinux (C10).** The settings page's Colours has "Like
  the desktop": the desktop's look (goframework's look.json, read by
  desktop-look; terminal-ui's opt-in desktoplook, R1041), dark or light as
  the pack is, its accent on the focused border, titles, selection and
  controls, followed as it changes. The colours file's own lines still go
  on top. The default stays the terminal's own colours: on blinux there is
  no desktop to follow.
- **Activity marks (A5).** Window ▸ Watch for activity or silence… (or
  `--do watch WINDOW activity|silence|none`): a window not looked at is
  marked on the taskbar, the rail and its workspace's name, as tmux marks
  them: `#` its program started writing, `~` it has written nothing for 30
  seconds, `!` it rang the bell (always watched). Looking at it takes the
  mark away. terminald tells each session's Writing, Wrote and Bell
  (termapi 1.2.0): Writing changes twice a burst, at its start and 2 seconds
  after its end, so a program writing without end costs nothing more. The
  daemon marks (wsapi 1.10.0, Window.Watch and Mark), so every screen shows
  the same marks, and hooks get window-marked with WORKSPACE_MARK.
- **The Terminal's tabs are the workspace's windows (K2).** Nothing to
  build: the windows are terminald's sessions, and every Terminal renderer
  (the clinux window, terminal-tui over SSH, terminal-wui) shows all the
  user's sessions as tabs. Typing in a tab types in the window, a tab
  renamed renames the window, a tab closed closes it. Checked in the VM
  test: a tab renamed in terminal-tui is named so on the workspace's rail.
- **Overview and number keys (B10).** Alt+0 shows every workspace's
  windows as tiles, their last lines live, their marks and workspaces on
  their titles; arrows choose, Enter or a click goes there, Escape goes
  back. Alt+1 to Alt+9 show the workspaces by their place. The owner's
  exception to F-keys only (2026-12-27); a program that needs Alt+digits
  gets them with Give the F-keys to the window.
- **A right click opens what is under it (G2).** The word there (a link, a
  path, file:line) goes to the plumber, as Open from the screen. Where the
  program has taken the mouse (vim, htop) the click is the program's;
  Shift+right click is the workspace's (terminalview's rule).
- **Tag lines (G3).** Each window's top border carries words, `[Zoom]
  [Float] [Close]` by default, acme's tag: a click on a word of the
  workspace's (Zoom, Float, Close, Minimise, Find, Rename, Record, Save,
  Pick, Open, Watch, Compose) runs it on that window; any other word is
  typed in the window as a command line (`[make]`, `[go test]`), unless a
  program runs there. Window ▸ Edit the tag line…; Settings ▸ Windows turns
  them off. The border is the workspace's, so a program's own mouse use is
  never in the way.
- **Several monitors (E3).** terminal-workspace-console shows a screen of
  the desk on each monitor of the card, side by side for the pointer. Each
  monitor shows its own workspace: the one used last is the desk's current
  one (it sizes the windows, follows `--do`); the others keep theirs. The
  keys go to the monitor clicked last; Alt+Tab gives them to the next one
  (the pointer moves there to tell which). Monitors plugged in later wait
  for the next start. Checked in a VM with a card of two outputs
  (scripts/qemu-workspace-monitors-test.gos).
- **Left of the picks, and why** (2026-12-27): B11 a desk larger than the
  screen and B15 a workspace inside a window (a window running `ssh host
  terminal-workspace-environment` already does the remote case); G5
  windows as files; J1/J3/J6 several machines and our own protocol; K3
  replaying what was done is a shell script of `--do` lines, not a tape
  format of its own.

## What it needs from goframework (expected)
- find in the scrollback (R928, already asked for);
- likely: a terminal-ui Backend that draws a screen into raw pixels for the own
  console (or that stays in blinux: to be judged by the boundary test);
- each found need goes to app-requests.md with a row, as usual.

## Decisions for the owner
- The features: picked (2026-12-26), merged in terminal-workspace-features.md.
- Decided 2026-12-26: menus allowed in text; no plugins at first, never other
  systems' plugins; no input method; no browser; no speech or braille.
- Decided 2026-12-26 (the owner): the programs are
  `terminal-workspace-environment` (the screen) and
  `terminal-workspace-environmentd` (the daemon); a new blinux daemon owns
  workspaces, windows and layouts, and terminald stays as it is (its attach
  helper made public); the workspace's keys are F-keys only, with no prefix.
- Whether `ssh host` lands in the workspace by default for a user who
  turned it on.
- Decided 2026-12-26 too: plain login, workspace on demand; its own settings
  page; the image ships only the console, workspace and Terminal; no phone apps
  or native clients for other devices.
