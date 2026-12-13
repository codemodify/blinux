#!/usr/bin/env bash
set -euo pipefail
[[ ${BASELINE_SANDBOX_E2E_DISPOSABLE:-} == 1 ]] || exit 99
user=${BASELINE_SANDBOX_TEST_USER:-sandbox-test}
uid=$(id -u "$user")
store=${BASELINE_SANDBOX_TEST_STORE:-/sandbox-data/store}
binary=/usr/lib/baseline/baseline-sandbox
baseline() { runuser -u "$user" -- env HOME="$(getent passwd "$user" | cut -d: -f6)" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$binary" --store "$store" "$@"; }
reject() { if "$@"; then printf 'Expected rejection: %q\n' "$*" >&2; exit 90; fi; }
baseline --yes network demo offline
baseline run demo /bin/bash -c 'set -e; test "$(id -u)" = 1000; test ! -e /sandbox-data; test ! -e /home/sandbox-test; test ! -e /run/user/1001/bus; test ! -w /usr/bin/bash; grep -q "NoNewPrivs:.*1" /proc/self/status; grep -q "Seccomp:.*2" /proc/self/status; echo durable-state > "$HOME/canary"'
set +e
baseline run demo /bin/bash -c 'exit 42'
rc=$?
set -e
[[ $rc == 42 ]]
for unused in {1..5}; do reject baseline run --background demo /command-does-not-exist; done
set +e; baseline run demo /command-does-not-exist; rc=$?; set -e
[[ $rc == 127 ]]
# Missing mandatory setup protection cannot start the target command.
init=/usr/lib/baseline/baseline-sandbox-init
mv "$init" "$init.e2e-disabled"
trap 'test ! -f "$init.e2e-disabled" || mv "$init.e2e-disabled" "$init"' EXIT
reject baseline run --background demo /bin/bash -c 'touch "$HOME/unexpected-unprotected-start"'
[[ ! -e "$store/demo/data/home/unexpected-unprotected-start" ]]
mv "$init.e2e-disabled" "$init"
trap - EXIT
baseline run --background demo /bin/bash -c 'trap "exit 0" TERM; echo background-ready; while :; do sleep 1; done'
baseline status demo | grep 'baseline-sandbox-'
baseline logs demo | grep background-ready
baseline stop demo
baseline status demo | grep 'No running managed processes'
# Incomplete stops must retain state and permissions and must not force-kill.
baseline run --background demo /bin/bash -c 'trap "" TERM; while :; do sleep 1; done'
reject baseline --yes network demo internet
baseline permissions demo | grep '"network": "offline"'
baseline status demo | grep 'baseline-sandbox-'
# Fixture cleanup is explicit, outside the product's no-force-kill interface.
units=$(baseline status demo | sed -n '/^baseline-sandbox-.*\.service$/p')
for unit in $units; do runuser -u "$user" -- env XDG_RUNTIME_DIR="/run/user/$uid" systemctl --user kill --signal=SIGKILL --kill-whom=all "$unit"; done
sleep 0.3
baseline status demo | grep 'No running managed processes'
external=$(mktemp -d /tmp/baseline-external.XXXXXX)
chown "$user:$user" "$external"
printf 'external-safe\n' > "$external/sentinel"
chmod 644 "$external/sentinel"
baseline --yes grant demo folder "$external" /mnt/external
baseline run demo /bin/bash -c 'set -e; grep external-safe /mnt/external/sentinel; test ! -w /mnt/external/sentinel; if echo bad >/mnt/external/new-file 2>/dev/null; then exit 91; fi'
reject baseline --yes clone demo rejected-clone
baseline --yes --no-copy-grants clone demo copied
baseline permissions copied | grep '"network": "offline"'
baseline run copied /bin/bash -c 'set -e; grep durable-state "$HOME/canary"; test ! -e /mnt/external; echo clone-only > "$HOME/canary"'
baseline run demo /bin/bash -c 'grep durable-state "$HOME/canary"'
reject baseline del copied </dev/null
baseline --yes del copied
[[ -f "$external/sentinel" ]]
# Failed package resolution and protected-runtime removal cannot activate.
before=$(sha256sum "$store/demo/metadata.json")
reject baseline --yes install demo definitely-nonexistent-baseline-package-2026
[[ "$before" == "$(sha256sum "$store/demo/metadata.json")" ]]
reject baseline --yes remove demo bash
[[ "$before" == "$(sha256sum "$store/demo/metadata.json")" ]]
baseline --yes remove demo jq
baseline run demo /bin/bash -c 'set -e; ! command -v jq; grep durable-state "$HOME/canary"'
baseline --yes install demo jq
baseline run demo jq --version
baseline --yes update --all
baseline run demo /bin/bash -c 'grep durable-state "$HOME/canary"'
baseline --yes revoke demo folder /mnt/external
[[ -f "$external/sentinel" ]]
rm -rf "$external"
printf 'PASS isolation, exit status, background readiness/logs, graceful/refused stop, clone, failed plans, remove/install/update, durable data\n'
