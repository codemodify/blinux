# The Terminal Workspace at login, for a user who turned it on
# (terminal-workspace-environment --at-login on, or console): a login shell
# on a text console (the kernel's VTs) becomes the workspace. With
# "console" in the at-login file it is drawn on the graphics card by
# terminal-workspace-console; where that cannot start (no card it may
# take, no seat) the text console's workspace takes its place. Leaving it
# (Shift+F8) leaves the shell under it, so the user is never locked out;
# an SSH login or a desktop terminal is left alone. The plain login stays
# the default.
case "$-" in *i*) ;; *) return 0 2>/dev/null || exit 0 ;; esac
if [ -z "$TERMINAL_WORKSPACE" ] && [ -e "$HOME/.config/terminal-workspace-environment/at-login" ] &&
  command -v terminal-workspace-environment >/dev/null 2>&1; then
  case "$(tty 2>/dev/null)" in
  /dev/tty[0-9]*)
    if [ "$(cat "$HOME/.config/terminal-workspace-environment/at-login" 2>/dev/null)" = console ] &&
      command -v terminal-workspace-console >/dev/null 2>&1; then
      TERMINAL_WORKSPACE=1 terminal-workspace-console 2>"${XDG_RUNTIME_DIR:-/tmp}/terminal-workspace-console.log" ||
        TERMINAL_WORKSPACE=1 terminal-workspace-environment
    else
      TERMINAL_WORKSPACE=1 terminal-workspace-environment
    fi
    ;;
  esac
fi
