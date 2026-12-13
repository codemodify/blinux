# Start the installer on the first console. Quitting it leaves a shell.
if [[ "$(tty)" == /dev/tty1 && -z "${BASELINE_INSTALLER_SHOWN:-}" ]]; then
  export BASELINE_INSTALLER_SHOWN=1
  baseline-install-tui
fi
