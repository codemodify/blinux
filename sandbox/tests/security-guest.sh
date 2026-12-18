#!/usr/bin/env bash
set -euo pipefail
[[ ${SYSTEM_SANDBOX_E2E_DISPOSABLE:-} == 1 ]] || exit 99
user=${SYSTEM_SANDBOX_TEST_USER:-sandbox-test}
uid=$(id -u "$user")
store=${SYSTEM_SANDBOX_TEST_STORE:-/sandbox-data/store}
binary=/usr/lib/system-sandbox/system-sandbox
home=$(getent passwd "$user" | cut -d: -f6)
userenv() { runuser -u "$user" -- env HOME="$home" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@"; }
blinux() { userenv "$binary" --store "$store" "$@"; }
reject() { if "$@"; then printf 'Expected rejection: %q\n' "$*" >&2; exit 90; fi; }
blinux --yes network demo offline
blinux --yes install demo glib2 jq
# A real harmless bus provider demonstrates the permitted call works while the
# actual user service-manager bus name is inaccessible through the proxy.
provider=$(mktemp /tmp/blinux-notifications.XXXXXX.py)
chmod 644 "$provider"
cat > "$provider" <<'PYTHON'
from gi.repository import Gio, GLib
xml = '<node><interface name="org.freedesktop.Notifications"><method name="GetCapabilities"><arg type="as" direction="out"/></method></interface></node>'
info=Gio.DBusNodeInfo.new_for_xml(xml)
def method(conn,sender,path,interface,name,parameters,invocation):
 invocation.return_value(GLib.Variant('(as)',(['body'],)))
def acquired(conn,name):
 conn.register_object('/org/freedesktop/Notifications',info.interfaces[0],method,None,None)
Gio.bus_own_name(Gio.BusType.SESSION,'org.freedesktop.Notifications',Gio.BusNameOwnerFlags.NONE,acquired,None,None)
GLib.MainLoop().run()
PYTHON
userenv python3 "$provider" >/tmp/blinux-notifications.log 2>&1 &
provider_pid=$!
trap 'kill "$provider_pid" 2>/dev/null || true; rm -f "$provider"' EXIT
sleep 0.5
userenv gdbus call --session --dest org.freedesktop.systemd1 --object-path /org/freedesktop/systemd1 --method org.freedesktop.DBus.Peer.Ping
blinux --yes grant demo notifications
blinux run demo gdbus call --session --dest org.freedesktop.Notifications --object-path /org/freedesktop/Notifications --method org.freedesktop.Notifications.GetCapabilities | grep body
reject blinux run demo gdbus call --session --dest org.freedesktop.systemd1 --object-path /org/freedesktop/systemd1 --method org.freedesktop.DBus.Peer.Ping
blinux --yes revoke demo notifications
reject blinux run demo gdbus call --session --dest org.freedesktop.Notifications --object-path /org/freedesktop/Notifications --method org.freedesktop.Notifications.GetCapabilities
# A package-reported post-transaction hook failure may return success from
# alpm_trans_commit; blinux must still reject activation. Only this disposable
# fixture injects a root-owned test hook into the active package tree.
generation=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["generation"])' "$store/demo/metadata.json")
hook="$store/demo/generations/$generation/root/etc/pacman.d/hooks/blinux-test-failure.hook"
userenv mkdir -p "$(dirname "$hook")"
cat > "$hook" <<'HOOK'
[Trigger]
Operation = Remove
Type = Package
Target = jq

[Action]
Description = Deliberate failure for candidate publication test
When = PostTransaction
Exec = /usr/bin/false
HOOK
chown "$user:$user" "$(dirname "$hook")" "$hook"
before=$(sha256sum "$store/demo/metadata.json")
reject blinux --yes remove demo jq
[[ "$before" == "$(sha256sum "$store/demo/metadata.json")" ]]
rm "$hook"
blinux run demo jq --version
blinux run demo /bin/bash -c 'grep durable-state "$HOME/canary"'
# An explicitly requested package formerly installed as a dependency stays
# explicit even when its requesting package was already present.
blinux --yes install demo oniguruma
blinux --yes remove demo jq
blinux run demo /bin/bash -c 'test -f /usr/lib/libonig.so; ! command -v jq'
blinux --yes install demo jq
printf 'PASS notification allow/deny/revoke, post-hook rejection without activation, explicit dependency retention\n'
