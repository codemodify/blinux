# The Terminal Workspace: the features (2026-12-26)

The owner picked 329 features from 64 programs in the feature report
(https://claude.ai/artifact/PQrJxapkx8Q76B7CU2EDvo). Many were the same feature
in several programs. Here they are merged: one line per feature, with the
programs it came from. The owner's answers on the four that clashed with
earlier decisions (2026-12-26) are marked **decided**.

**It is a terminal-only workspace** (the owner, 2026-12-26): no browser way in,
no speech or braille, no phone apps or native clients for other devices (any
device with an SSH client still reaches it in a terminal).

**Also decided 2026-12-26:** the machine keeps the plain text login and the
workspace starts on demand, for a user who turns it on; the workspace has its own
settings page; the blinux image ships only the console, the workspace and the
Terminal, and every app (file manager, image viewer, system monitor, games) comes
from App Katalog. The frame they go into is [terminal-workspace.md](terminal-workspace.md).

## A. Sessions that last

| # | feature | from |
|---|---|---|
| A1 | A daemon keeps every program running; close the screen, detach, come back from anywhere and find it as it was | tmux, Screen, dtach, TUIOS, Herdr, Muxy, Termdesk, vtm, twin |
| A2 | Named sessions, with a list to switch, rename and end them | tmux, byobu, zellij |
| A3 | After a restart: layouts, folders and commands come back, and each pane's last screen; commands start again only after a key press (a process itself can't come back) | zellij, Rex, TUIOS, Termdesk |
| A4 | The workspace updates itself to a new version while every program keeps running | Termdesk |
| A5 | A pane watched for activity or for silence, and a mark on the bar when it happens | Screen |

## B. Windows, panes and workspaces

| # | feature | from |
|---|---|---|
| B1 | Tabs (windows) inside a session, named after what runs in them | tmux, Screen, kitty, WezTerm, Rex, Herdr, Muxy |
| B2 | Split panes, sideways and up-down, resized with keys or by dragging | tmux, Screen, byobu, fbpad, kitty, Termdesk, Muxy, Rex |
| B3 | Automatic tiling with layouts (main area and stack, grid, spiral, columns), one key cycles them | dvtm, tmux, TUIOS, kitty, Desktop-TUI, Termdesk, acme, omarchy |
| B4 | Overlapping windows: move, resize, raise, snap to a side, maximise, minimise, tile, cascade, with shadows | Turbo Vision, Jexer, twin, vtm, Termdesk, Desktop-TUI, TUIOS |
| B5 | Floating panes over the tiled ones; pop-ups that close when their command ends; a scratchpad shown and hidden by a key | tmux, zellij, TUIOS, kitty, omarchy |
| B6 | Zoom: one pane fills the screen, and back | tmux, zellij, TUIOS |
| B7 | Stacked or minimised panes shrink to a title line | zellij, dvtm |
| B8 | Hidden windows, listed and brought back with one click | rio |
| B9 | Workspaces (nine, or tags that can show several at once) | TUIOS, dvtm, fbpad, WezTerm, Wave, omarchy |
| B10 | An overview of every window as thumbnails; big numbers on panes to jump by number | Termdesk, tmux |
| B11 | A desktop larger than the screen, with pointers at the edges to windows off screen | twin, vtm |
| B12 | Draw a rectangle with the mouse to open a window there | rio |
| B13 | Go to anything: one fuzzy list of sessions, workspaces, windows, panes and agents | tmux, twin, TUIOS |
| B14 | Layouts as files: tabs, panes, folders and commands; a project's own file opens its windows (after the user approves it); saved and loaded | zellij, TUIOS, kitty, byobu, Termdesk, acme, rio |
| B15 | A workspace inside a window of another (local or remote) | vtm, rio |
| B16 | A side rail listing sessions, projects, files, git state and agents | TUIOS, Herdr, Muxy |

## C. The desktop around them

| # | feature | from |
|---|---|---|
| C1 | A status bar: workspaces, clock, CPU, memory, battery, network, updates, the user's own items; parts are clickable | tmux, Screen, byobu, dvtm, omarchy, Termdesk, Desktop-TUI |
| C2 | A taskbar or dock: launchers and running windows | vtm, Termdesk, TUIOS, Desktop-TUI |
| C3 | An app launcher: fuzzy over installed apps and commands, most used first; apps described by small files | TUIOS, omarchy, Desktop-TUI |
| C4 | A command palette over every action, and a command line for typed commands | TUIOS, Termdesk, tmux |
| C5 | Key hints: after the prefix the next keys show; a help screen lists all; clickable keys on the bottom line | zellij, TUIOS, byobu, Turbo Vision, Termdesk |
| C6 | **decided: yes.** Menus: a menu bar, pull-down menus, a menu per window, mouse menus. clinux's no-menus rule is for graphics only | Turbo Vision, twin, Termdesk, rio, tmux |
| C7 | Notifications: a toast in a corner, and a list of them to open later | Termdesk |
| C8 | Widgets: a system monitor (boxes, graphs, processes) and the user's own widgets | Wave, btop, Termdesk |
| C9 | **decided: the workspace's own page.** Settings on one page, applied at once; a theme editor; live reload | TUIOS, byobu, btop, fbpad, twin, Jexer |
| C10 | Themes: one switch restyles everything; wallpapers per theme | tmux, omarchy, Termdesk, TUIOS, Muxy, btop, yaft, fbterm |
| C11 | Small tools: clock, calculator and the like | twin, Desktop-TUI |
| C12 | A failed app shows its error in its window instead of vanishing | Desktop-TUI |
| C13 | Games, from App Katalog | Termdesk |
| C14 | A lock screen | Screen, fbpad, kmscon |

## D. Keys, mouse and copying

| # | feature | from |
|---|---|---|
| D1 | A prefix key and modes; a lock mode that passes every key to the program; F-keys for the common actions; every key can be changed | Termdesk, zellij, byobu, tmux, TUIOS |
| D2 | The mouse everywhere: focus, drag borders, scroll, click any control | tmux, dvtm, Turbo Vision, gpm, btop |
| D3 | Copy mode: scroll back with vim keys, search, select, copy; scrollback in a pager | tmux, Screen, dvtm, TUIOS, Termdesk, fbpad, kitty |
| D4 | Select with the mouse (double click a word, triple click a line) and paste, on the bare console too | gpm, fbterm, twin |
| D5 | One clipboard everywhere, with a history to pick from | tmux, Termdesk, omarchy, Turbo Vision, Jexer |
| D6 | Type once into several panes at the same time | tmux, byobu, dvtm, TUIOS, kitty |
| D7 | A composer: write long input, then send it to one pane or to all | Muxy |
| D8 | Every key and modifier told apart (kitty's keyboard protocol) | Notcurses |

## E. Our own console (in place of the kernel's)

| # | feature | from |
|---|---|---|
| E1 | Draws straight on the graphics card (DRM/KMS) or a framebuffer, fast | kmscon, fbterm, yaft |
| E2 | Real fonts, sized to each monitor, zoom with Ctrl and the wheel | kmscon, fbterm, yaft |
| E3 | Each monitor its own resolution and rotation, plugged in while running; several at once | kmscon, fbterm, Jexer |
| E4 | Full colour and today's terminal codes; Unicode with wide scripts and emoji; big characters | kmscon, yaft, fbterm, Notcurses, Jexer, vtm, Turbo Vision |
| E5 | Keyboard layouts, changed at once | kmscon |
| E6 | **decided: no.** The plain text login stays; our console starts after login, for the workspace | kmscon |
| E7 | Not with the plain login: the disk's password is asked before our console runs (later, if wanted) | kmscon |
| E8 | Each console its own font and colours | kmscon |
| E9 | Kernel messages kept off the screen | fbterm |
| E10 | Recording and playback; a screenshot as text or as a picture | kmscon, fbpad, Turbo Vision, omarchy |
| E11 | Programs' own character shapes (soft fonts) | yaft |
| E12 | **decided: no.** An input method stays out: English typing only, every language still displays | fbterm |

## F. Pictures

| # | feature | from |
|---|---|---|
| F1 | Pictures in panes through kitty's protocol (full colour, sent once and shown many times, layers, placement, animation, placeholders that survive in panes) and sixel, also over SSH | kitty graphics, sixel, kitty, TUIOS, Termdesk |
| F2 | Pictures mixed with text and windows; video; drawn as blocks where pixels can't go | Jexer, Notcurses, FIM |
| F3 | A graphics program draws only inside its own pane | fbpad |
| F4 | An image viewer: many formats, zoom, pan, slide show, rotate, file lists, vim keys, status line | FIM |
| F5 | Layers that overlap and can be partly transparent | Notcurses |

## G. Plan 9's ideas

| # | feature | from |
|---|---|---|
| G1 | The plumber: rules say what opens a path, `file:line`, a link or an address; it starts the program if needed | acme, the plumber |
| G2 | Click to act on text: one click opens it, another runs it, two buttons together pass it to a command | acme |
| G3 | A tag line above each window: its commands as editable words | acme |
| G4 | A text window you can edit: fix a command anywhere and send it again; hold several lines and send them at once | rio |
| G5 | Every window is a set of files that programs read, write and control | rio, acme |

## H. Apps and programs

| # | feature | from |
|---|---|---|
| H1 | Any program in a window (a pseudo-terminal), with the mouse passed through | twin, vtm, Jexer, Termdesk, Desktop-TUI |
| H2 | Command panes: show the exit code when done, Enter runs again | zellij |
| H3 | Toolkit parts for apps: editor with block selection, viewers, trees, file and folder pickers, dialogs, data grid, help windows | Turbo Vision, Jexer, Desktop-TUI |
| H4 | A file manager: three columns, previews, tabs, background copies, search | Yazi (commander-tui) |
| H5 | A system monitor | btop |
| H6 | Text apps for system jobs: Wi-Fi, Bluetooth, sound (system-config's text UI) | omarchy |
| H7 | The suite's apps: calculator, sheets, editor, app store | vtm |
| H8 | The same program in a terminal or in its own window (the workspace in a clinux window) | vtm, Jexer |
| H9 | Small built-in tools: pick a link or path on screen with a few keys, Unicode input, diff | kitty |

## I. Coding agents

| # | feature | from |
|---|---|---|
| I1 | Each pane's state (working, waiting, done, failed) found from the program or told by it; any program can report | Herdr, TUIOS, Muxy |
| I2 | An inbox: approvals, questions and errors from every session, answered with a key | TUIOS |
| I3 | Agents resumed after a restart | Herdr |
| I4 | **decided: no.** Phone apps | Muxy |

## J. Many machines, many people

| # | feature | from |
|---|---|---|
| J1 | Panes from several machines in one workspace; the remote side installed on request; reconnects alone | Herdr, Muxy |
| J2 | Several people in one session, each with their own cursor | tmux, zellij, vtm |
| J3 | A fast protocol of our own over SSH, each client with its own scrollback, compressed | vtm, Rex, twin |
| J4 | A real login on the remote machine | Rex |
| J5 | **decided: no.** Native clients on other systems and devices; an SSH client is enough | Rex, vtm, Turbo Vision, yaft |
| J6 | Programs on another machine open windows here | twin |
| J7 | The workspace shown on the console, in any terminal, or inside another workspace | twin, vtm |

## K. Scripting and control

| # | feature | from |
|---|---|---|
| K1 | Every action is a command: a CLI and a socket, hooks on events | tmux, Herdr, Muxy, kitty, Rex, vtm |
| K2 | Control mode: a client (the clinux Terminal) shows the workspace's windows as its own tabs | tmux |
| K3 | Record and replay what was done, or run it unattended | TUIOS |
| K4 | **decided: not at first.** Plugins may come later, in our own form; other systems' plugins (Herdr's or anyone's) will never run here. The first builds have none | Herdr, Muxy, twin |

## Quality the picks ask for (not features to build, but rules)
Any screen size, the terminal put back right after a crash, fast and safe for
many threads, pure Go, every system goframework targets.

## Not picked
The tmux helpers (session savers, sessionizer, sesh, tmuxinator), Charm, Textual,
sharing and web (tmate, upterm, ttyd, GoTTY, zellij's web client), mosh and Eternal
Terminal, atuin, Warp, Ghostty, speech and braille, lazygit, helix, k9s, fzf.
