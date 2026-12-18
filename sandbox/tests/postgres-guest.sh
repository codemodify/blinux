#!/usr/bin/env bash
set -euo pipefail
[[ ${SYSTEM_SANDBOX_E2E_DISPOSABLE:-} == 1 ]] || exit 99
user=${SYSTEM_SANDBOX_TEST_USER:-sandbox-test}
uid=$(id -u "$user")
store=${SYSTEM_SANDBOX_TEST_STORE:-/sandbox-data/store}
binary=/usr/lib/system-sandbox/system-sandbox
blinux() { runuser -u "$user" -- env HOME="$(getent passwd "$user" | cut -d: -f6)" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$binary" --store "$store" "$@"; }
blinux --yes network demo offline
blinux --yes install demo postgresql
blinux run demo /bin/bash -c 'set -e; mkdir -p "$HOME/postgres-socket"; if ! test -f "$HOME/postgres-data/PG_VERSION"; then initdb -D "$HOME/postgres-data" --no-locale --encoding=UTF8 --auth-local=peer --auth-host=scram-sha-256; fi'
blinux run --background demo postgres -D /home/sandbox/postgres-data -k /home/sandbox/postgres-socket -h ''
blinux run demo /bin/bash -c 'for attempt in $(seq 1 30); do pg_isready -h "$HOME/postgres-socket" && break; sleep 1; done; psql -h "$HOME/postgres-socket" -d postgres -Atc "SELECT 40+2"' | grep '^42$'
blinux run demo /bin/bash -c 'if pg_isready -h 127.0.0.1 -t 2; then exit 1; fi'
blinux stop demo
blinux status demo | grep 'No running managed processes'
printf 'PASS real PostgreSQL background service and separate client communicate through private Unix socket while offline; no TCP listener\n'
