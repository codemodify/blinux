#!/usr/bin/env python3
"""Run inside a disposable Baseline guest after installation or a trial reboot.

Checks actual mounts, package files, terminal services, account
ownership and networking. It neither accepts QGA readiness alone as health nor
repairs faults.
"""
from __future__ import annotations
import argparse
import json
import os
from pathlib import Path
import pwd
import subprocess
import sys
import tempfile


def command(*args):
    result = subprocess.run(args, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30)
    if result.returncode:
        raise AssertionError(f"{' '.join(args)} failed: {result.stderr.strip() or result.stdout.strip()}")
    return result.stdout.strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--user", required=True)
    parser.add_argument("--slot", choices=("a", "b"), required=True)
    parser.add_argument("--dns-name", default="archive.archlinux.org")
    parser.add_argument(
        "--expect-no-network",
        action="store_true",
        help="require only loopback and no routes instead of checking DNS",
    )
    args = parser.parse_args()
    if os.geteuid() != 0 or not Path("/usr/lib/baseline/core-id").is_file():
        parser.error("run as root inside a freshly installed Baseline test guest")
    evidence = {}
    core = Path("/usr/lib/baseline/core-id").read_text().strip()
    slot = Path("/usr/lib/baseline/slot").read_text().strip()
    assert slot == args.slot, f"expected slot {args.slot}, found {slot}"
    evidence.update(core=core, slot=slot, kernel=command("uname", "-r"))
    cmdline = dict(item.split("=", 1) for item in Path("/proc/cmdline").read_text().split() if "=" in item)
    assert cmdline.get("baseline.core") == core, "kernel command line and immutable core identity differ"
    state = json.loads(Path("/baseline/update/state.json").read_text())
    deployment_id = cmdline.get("baseline.deployment")
    assert deployment_id, "missing deployment boot selection"
    deployment = json.loads(Path(f"/baseline/update/deployments/{deployment_id}.json").read_text())
    assert deployment["kernel"] == evidence["kernel"], "running kernel differs from deployment manifest"
    assert state["confirmed"] == deployment_id and not state.get("pending"), "boot was not automatically confirmed"
    assert deployment.get("physical_healthy"), "initial/trial boot lacks physical health evidence"
    evidence["deployment"] = deployment_id
    root_options = command("findmnt", "-n", "-o", "OPTIONS", "/").split(",")
    assert "ro" in root_options and "rw" not in root_options, "core root is writable"
    actual_uuid = command("findmnt", "-n", "-o", "PARTUUID", "/")
    assert actual_uuid.lower() == deployment["partuuid"].lower(), "running partition differs from deployment"
    var_source = command("findmnt", "-n", "-o", "FSROOT", "--target", "/var/lib/pacman")
    state_generation = deployment.get("state_generation") or core
    assert f"/state/cores/{state_generation}/var" in var_source, "pacman database is not private to this deployment"
    evidence["var_source"] = var_source
    for path in ("/etc", "/var", "/home", "/srv"):
        with tempfile.NamedTemporaryFile(prefix=".baseline-state-check-", dir=path):
            pass
    for path in ("/etc", "/var", "/home", "/srv", "/etc/passwd"):
        st = os.stat(path)
        assert st.st_uid == 0 and not st.st_mode & 0o022, f"unsafe machine path ownership/mode: {path}"
    user = pwd.getpwnam(args.user)
    assert user.pw_uid != 0, "administrator account must not be root"
    assert Path(user.pw_dir).is_dir(), "persistent user home missing"
    assert os.stat(user.pw_dir).st_uid == user.pw_uid, "home ownership differs from account"
    command("runuser", "-u", args.user, "--", "/usr/bin/bash", "-c", "test -r /etc/passwd && test -w \"$HOME\" && tmux -V")
    command("sudo", "-l", "-U", args.user)
    command("pacman", "-Qk", "linux", "bash", "systemd", "tmux")
    for service in ("systemd-networkd", "systemd-resolved", "iwd", "getty@tty1", "getty@tty2", "systemd-timesyncd"):
        command("systemctl", "is-active", "--quiet", service + ".service")
    # Bluetooth skips itself on a machine without an adapter, so check the choice.
    command("systemctl", "is-enabled", "--quiet", "bluetooth.service")
    definition = Path("/usr/lib/baseline/distro.json")
    start = json.loads(definition.read_text()).get("start", "terminal") if definition.is_file() else "terminal"
    target = {"terminal": "multi-user.target", "graphical": "graphical.target"}[start]
    assert command("systemctl", "get-default") == target, f"this system must start {start}"
    if args.expect_no_network:
        interfaces = sorted(path.name for path in Path("/sys/class/net").iterdir())
        routes = command("ip", "-o", "route", "show").splitlines()
        assert interfaces == ["lo"], f"unexpected network interfaces: {interfaces}"
        assert not routes, f"unexpected network routes: {routes}"
        evidence["network"] = {"interfaces": interfaces, "routes": routes}
    else:
        command("getent", "ahosts", args.dns_name)
        evidence["dns"] = args.dns_name
    evidence["packages"] = command("pacman", "-Q", "linux", "bash", "systemd", "tmux").splitlines()
    evidence["result"] = "passed"
    print(json.dumps(evidence, indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, AssertionError, subprocess.SubprocessError, ValueError, KeyError) as error:
        print(f"installed-core check failed: {error}", file=sys.stderr)
        sys.exit(1)
