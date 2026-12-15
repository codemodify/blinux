# Start the installer on the first console. Quitting it leaves a shell. A spinoff may
# have its own; if that one cannot start, the terminal installer is used.
if [[ "$(tty)" == /dev/tty1 && -z "${BASELINE_INSTALLER_SHOWN:-}" ]]; then
  export BASELINE_INSTALLER_SHOWN=1
  own=""
  [[ -r /usr/share/baseline/installer-command ]] && read -r own </usr/share/baseline/installer-command
  if [[ -z "$own" ]] || ! "$own"; then
    [[ -n "$own" ]] && printf '%s\n' "The installer $own did not work; this is the one in text."
    baseline-install-tui
  fi
fi
