# The Terminal Workspace at login, for a user who turned it on
# (terminal-workspace-environment --at-login on): a login shell on a text
# console (the kernel's VTs) becomes the workspace. Leaving it (Shift+F8)
# leaves the shell under it, so the user is never locked out; an SSH login
# or a desktop terminal is left alone. The plain login stays the default.
case "$-" in *i*) ;; *) return 0 2>/dev/null || exit 0 ;; esac
if [ -z "$TERMINAL_WORKSPACE" ] && [ -e "$HOME/.config/terminal-workspace-environment/at-login" ] &&
  command -v terminal-workspace-environment >/dev/null 2>&1; then
  case "$(tty 2>/dev/null)" in
  /dev/tty[0-9]*)
    TERMINAL_WORKSPACE=1 terminal-workspace-environment
    ;;
  esac
fi
