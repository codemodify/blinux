#!/usr/bin/env bash
set -euo pipefail
[[ ${SYSTEM_SANDBOX_E2E_DISPOSABLE:-} == 1 ]] || exit 99
user=${SYSTEM_SANDBOX_TEST_USER:-sandbox-test}
uid=$(id -u "$user")
store=${SYSTEM_SANDBOX_TEST_STORE:-/sandbox-data/store}
binary=/usr/lib/system-sandbox/system-sandbox
blinux() { runuser -u "$user" -- env HOME="$(getent passwd "$user" | cut -d: -f6)" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$binary" --store "$store" "$@"; }
reject() { if "$@"; then printf 'Expected rejection: %q\n' "$*" >&2; exit 90; fi; }
blinux --yes network demo offline
blinux run demo /bin/bash -c 'set -e; test "$(id -u)" = 1000; test ! -e /sandbox-data; test ! -e /home/sandbox-test; test ! -e /run/user/1001/bus; test ! -w /usr/bin/bash; grep -q "NoNewPrivs:.*1" /proc/self/status; grep -q "Seccomp:.*2" /proc/self/status; echo durable-state > "$HOME/canary"'
set +e
blinux run demo /bin/bash -c 'exit 42'
rc=$?
set -e
[[ $rc == 42 ]]
for unused in {1..5}; do reject blinux run --background demo /command-does-not-exist; done
set +e; blinux run demo /command-does-not-exist; rc=$?; set -e
[[ $rc == 127 ]]
# Missing mandatory setup protection cannot start the target command.
init=/usr/lib/system-sandbox/system-sandbox-init
mv "$init" "$init.e2e-disabled"
trap 'test ! -f "$init.e2e-disabled" || mv "$init.e2e-disabled" "$init"' EXIT
reject blinux run --background demo /bin/bash -c 'touch "$HOME/unexpected-unprotected-start"'
[[ ! -e "$store/demo/data/home/unexpected-unprotected-start" ]]
mv "$init.e2e-disabled" "$init"
trap - EXIT
blinux run --background demo /bin/bash -c 'trap "exit 0" TERM; echo background-ready; while :; do sleep 1; done'
blinux status demo | grep 'system-sandbox-'
blinux logs demo | grep background-ready
blinux stop demo
blinux status demo | grep 'No running managed processes'
# Incomplete stops must retain state and permissions and must not force-kill.
blinux run --background demo /bin/bash -c 'trap "" TERM; while :; do sleep 1; done'
reject blinux --yes network demo internet
blinux permissions demo | grep '"network": "offline"'
blinux status demo | grep 'system-sandbox-'
# Fixture cleanup is explicit, outside the product's no-force-kill interface.
units=$(blinux status demo | sed -n '/^system-sandbox-.*\.service$/p')
for unit in $units; do runuser -u "$user" -- env XDG_RUNTIME_DIR="/run/user/$uid" systemctl --user kill --signal=SIGKILL --kill-whom=all "$unit"; done
sleep 0.3
blinux status demo | grep 'No running managed processes'
external=$(mktemp -d /tmp/blinux-external.XXXXXX)
chown "$user:$user" "$external"
printf 'external-safe\n' > "$external/sentinel"
chmod 644 "$external/sentinel"
blinux --yes grant demo folder "$external" /mnt/external
blinux run demo /bin/bash -c 'set -e; grep external-safe /mnt/external/sentinel; test ! -w /mnt/external/sentinel; if echo bad >/mnt/external/new-file 2>/dev/null; then exit 91; fi'
reject blinux --yes clone demo rejected-clone
blinux --yes --no-copy-grants clone demo copied
# Without the grants, a clone starts with the defaults, as a new sandbox does.
blinux permissions copied | grep '"network": "internet,local"'
blinux run copied /bin/bash -c 'set -e; grep durable-state "$HOME/canary"; test ! -e /mnt/external; echo clone-only > "$HOME/canary"'
blinux run demo /bin/bash -c 'grep durable-state "$HOME/canary"'
reject blinux del copied </dev/null
blinux --yes del copied
[[ -f "$external/sentinel" ]]
# Failed package resolution and protected-runtime removal cannot activate.
before=$(sha256sum "$store/demo/metadata.json")
reject blinux --yes install demo definitely-nonexistent-blinux-package-2026
[[ "$before" == "$(sha256sum "$store/demo/metadata.json")" ]]
reject blinux --yes remove demo bash
[[ "$before" == "$(sha256sum "$store/demo/metadata.json")" ]]
blinux --yes remove demo jq
blinux run demo /bin/bash -c 'set -e; ! command -v jq; grep durable-state "$HOME/canary"'
blinux --yes install demo jq
blinux run demo jq --version
blinux --yes update --all
blinux run demo /bin/bash -c 'grep durable-state "$HOME/canary"'
blinux --yes revoke demo folder /mnt/external
[[ -f "$external/sentinel" ]]
rm -rf "$external"
printf 'PASS isolation, exit status, background readiness/logs, graceful/refused stop, clone, failed plans, remove/install/update, durable data\n'
