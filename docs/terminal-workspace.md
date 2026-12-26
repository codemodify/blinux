# The Terminal Workspace: the plan (2026-12-26)

clinux is the graphical workspace. blinux gets its text twin: a full place to
work in, on the bare console, over SSH and in a browser, with no graphics stack.
The owner chose the shape on 2026-12-26: **a workspace daemon, the suite's own
model applied to text** (shape C of the research). Which features go in is the
owner's pick from the feature report; this file is the frame they go into.

## The idea in one picture

| clinux (graphics) | blinux (text) |
|---|---|
| the window manager owns the windows | the workspace daemon owns workspaces, panes and layouts |
| each app's GUI draws its window | each app's TUI draws in its pane |
| the panel: launcher, clock, tray | the bar: workspaces, clock, battery, network, notices |
| coda-lock: login and lock | a text login and lock that land in the last workspace |
| Settings (system-config's GUI) | system-config's text UI, from the palette |
| the screen through the GPU | the console, SSH, or a browser: three ways in, one workspace |

## The parts

| part | what | where |
|---|---|---|
| `terminald` | already there: the user's sessions, each a program in a pseudo-terminal, kept when nothing is attached. Gains **splits and layouts** (its design left room for them), so the clinux Terminal gets them too | the terminal repo |
| the workspace daemon | per user: workspaces (one per project or task), each a layout of panes; a pane shows a terminald session. Saves layouts to disk, so a reboot brings the workspaces back with their programs started again. Hosts the bar, notices, the palette's list of actions | blinux |
| the workspace screen | the renderer: draws the bar, the panes, the palette, the home screen. A terminal-ui program, so it runs anywhere terminal-ui runs | blinux |
| ways in | the console (first the kernel's, later our own), `ssh host` (terminal-ui-serve-ssh, or `ssh host` then one command), a browser on 127.0.0.1 with a token (terminal-ui-serve-web), and a clinux Terminal window | blinux |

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
new owns a setting. The workspace's own settings (keys, theme, layouts) live
in system-config's Desktop group, under a Text workspace page.

## Steps

Each step ends tested in a VM, as everything else is.

1. **The frame on the kernel console.** After login on tty1, the workspace
   screen starts (not a bare shell). Workspaces, splits and tabs on
   terminald, the bar, key hints on the bottom line, the palette, a
   project picker, a floating scratch pane, layouts as small text files.
   Keys follow the Terminal's rules: one prefix, Ctrl+Space, and nothing
   that a shell needs.
2. **Apps.** A launcher over the installed TUIs (desktop entries that say
   they run in a terminal), system-config's text UI as the control panel,
   App Katalog's TUI, the home screen with tiles, notices.
3. **Anywhere.** The same workspace over SSH (attach from any machine,
   leave, come back), in a browser on 127.0.0.1, and in a clinux Terminal
   window. One clipboard through OSC 52. Sharing a workspace read-only or
   read-write with someone's public key, ended at will. All off until the
   user turns it on.
4. **Our own console.** In place of the kernel's: a Go console on the
   graphics card (DRM/KMS, as clinux's window manager talks to it), with
   real fonts, true colour, pictures (kitty's protocol and sixel, which
   terminal/vt already carries out), the mouse, and keymaps from
   system-config. A text login and lock screen on it.
5. **Polish.** One theme with clinux, speech and braille on the console,
   history across machines, an assistant only if the owner wants one.

## What it needs from goframework (expected)
- find in the scrollback (R928, already asked for);
- likely: splits in terminal-ui-widgets' TerminalView with a session each;
  a terminal-ui Backend that draws a screen into raw pixels for the own
  console (or that stays in blinux: to be judged by the boundary test);
- each found need goes to app-requests.md with a row, as usual.

## Decisions for the owner
- The features: picked from the feature report.
- Names: the daemon and the screen (blinux programs; clinux's are clinux-*).
- Whether terminald grows workspaces itself or the workspace daemon is a
  separate program on top of it (the plan above: splits in terminald,
  workspaces in blinux).
- Speech and braille: our own in Go, or BRLTTY and espeakup from Arch.
- Whether `ssh host` lands in the workspace by default for a user who
  turned it on.
