#!/usr/bin/env python3
"""Install with the installer's window, then use system-config, in disposable QEMU.

The installer and the settings window are driven by key presses on the machine's
own console. Changes are checked in the system, not in what system-config says.
Wi-Fi uses the kernel's simulated radios. Nothing of the host is shared.
"""
from __future__ import annotations

import argparse
import importlib.util
import json
from pathlib import Path
import sys
import time

ROOT = Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("baseline_qemu_fixture", ROOT / "scripts/qemu-test.py")
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)

USER, PASSWORD = "ann", "correct horse 7"
PLAIN = {" ": "spc", "-": "minus", "=": "equal", "/": "slash", ".": "dot", "\n": "ret", "\t": "tab"}

# Runs a command on a terminal of its own and answers its questions.
TERMINAL = r'''
import json,os,pty,select,sys,time
argv,answers,limit=json.loads(sys.argv[1]),json.loads(sys.argv[2]),float(sys.argv[3])
pid,fd=pty.fork()
if pid==0: os.execvp(argv[0],argv)
seen=b'';end=time.monotonic()+limit
while time.monotonic()<end:
    if select.select([fd],[],[],0.2)[0]:
        try: data=os.read(fd,65536)
        except OSError: break
        if not data: break
        seen+=data
    if answers and answers[0][0].encode() in seen:
        seen=seen.split(answers[0][0].encode(),1)[1]; time.sleep(0.3)
        os.write(fd,answers.pop(0)[1].encode())
else: os.kill(pid,9)
_,status=os.waitpid(pid,0)
sys.stdout.write(seen.decode(errors='replace')); sys.exit(os.waitstatus_to_exitcode(status) if not answers else 99)
'''


class Settings:
    def __init__(self, out, distro=None):
        self.distro = json.loads(distro.read_text()) if distro else {"id": "baselinelinux", "name": "Baseline Linux", "packages": []}
        self.vm = fixture.VM(out)
        self.shots = 0
        self.vm.on_password = lambda: (self.screen("disk-password"), self.type(PASSWORD + "\n"))

    def step(self, text):
        print("settings-e2e:", text, flush=True)

    # The console.
    def key(self, *names):
        self.vm.rpc(qmp=True).call("send-key", {"keys": [{"type": "qcode", "data": n} for n in names], "hold-time": 30})
        time.sleep(0.12)

    def type(self, text):
        for c in text:
            if c.isupper():
                self.key("shift", c.lower())
            else:
                self.key(PLAIN.get(c, c))

    def screen(self, name):
        self.shots += 1
        path = self.vm.out / f"{self.shots:02d}-{name}.png"
        self.vm.rpc(qmp=True).call("screendump", {"filename": str(path), "format": "png"})

    def text(self):
        # /dev/vcsu1 has the characters of the first console, four bytes each.
        raw = self.guest("cat /dev/vcsu1").decode("utf-32-le", errors="replace")
        return raw

    def see(self, text, timeout=30):
        deadline = time.monotonic() + timeout
        while text not in (shown := self.text()):
            if time.monotonic() > deadline:
                self.screen("missing")
                raise AssertionError(f"the console does not show {text!r}: {shown!r}")
            time.sleep(0.5)

    # The system.
    def run(self, script, timeout=90):
        return self.vm.execute(["/bin/bash", "-c", script], timeout=timeout)

    def guest(self, script, timeout=90):
        code, out, err = self.run(script, timeout)
        if code:
            raise AssertionError(f"{script!r} failed ({code}): {(out + err).decode(errors='replace')[-3000:]}")
        return out

    def same(self, script, want):
        got = self.guest(script).decode().strip()
        assert got == want, f"{script!r} gives {got!r}, not {want!r}"

    def fails(self, script, reason):
        code, out, err = self.run(script)
        text = (out + err).decode(errors="replace")
        assert code and reason in text, f"{script!r} gives {code}: {text}"

    def terminal(self, user, command, answers, code=0, timeout=40):
        got, out, err = self.vm.execute(["/usr/bin/python3", "-c", TERMINAL, 
                                         # runuser -c would take the terminal away.
                                         json.dumps(["setpriv", "--reuid", user, "--regid", user, "--init-groups", "--reset-env",
                                                     "/bin/bash", "-c", command]),
                                         json.dumps(answers), str(timeout)], timeout=timeout + 20)
        text = (out + err).decode(errors="replace")
        assert got == code, f"{user}: {command!r} gives {got}, not {code}: {text}"
        return text

    def install(self):
        self.step("install with the window on the console")
        self.see("Install " + self.distro["name"], 120)
        self.see("Your user name")
        self.screen("installer")
        self.key("tab"), self.key("tab"), self.key("ret")
        self.see("Type to search")
        self.type("lisbon")
        self.screen("search")
        self.key("ret")
        self.see("Europe/Lisbon")
        self.key("tab"), self.key("ctrl", "u")
        self.type("attic\t" + USER + "\t" + PASSWORD + "\t" + PASSWORD)
        self.key("ctrl", "s")
        self.see("Erase this disk?")
        self.screen("erase")
        self.key("tab"), self.key("ret")
        self.see("Restart now", 900)
        self.screen("installed")
        self.vm.stop()
        self.vm.start()
        self.vm.wait(420)

    def basics(self):
        self.step("what was chosen at installation is in place")
        self.guest("for i in $(seq 120); do case $(systemctl show -P Result -P ExecMainExitTimestampMonotonic -P ActiveState baseline-update-health | sort | xargs) in "
                   "'0 '*) ;; *inactive*success) exit 0;; *failed*) break;; esac; sleep 2; done; journalctl -b -u baseline-update-health --no-pager; exit 1", 300)
        self.same("cat /etc/hostname /etc/locale.conf /etc/vconsole.conf", "attic\nLANG=en_US.UTF-8\nKEYMAP=us")
        self.same("readlink -f /etc/localtime", "/usr/share/zoneinfo/Europe/Lisbon")
        self.same(". /etc/os-release; echo $ID, $NAME", f"{self.distro['id']}, {self.distro['name']}")
        self.guest("grep -q '^title " + self.distro["name"] + " ' /boot/loader/entries/*.conf")
        for package in self.distro["packages"]:
            self.guest("pacman -Q " + package)
        self.same("systemctl get-default", "graphical.target" if self.distro.get("start") == "graphical" else "multi-user.target")
        self.same("systemctl --failed --plain --no-legend", "")
        self.guest("locale -a | grep -qi '^fr_FR.utf8$'")
        self.guest("nft list table inet system_config | grep -q 'policy drop'")
        for area in json.loads(self.guest("system-config --json")):
            if area["id"] not in ("sound", "apps"):  # these belong to a user's session
                self.guest("system-config show " + area["id"])

        self.step("time, language and name")
        self.guest("system-config set time zone=Europe/Paris automatic=off && system-config do time set 'time=2027-03-04 05:06'")
        self.same("readlink -f /etc/localtime; date '+%Y-%m-%d %H'", "/usr/share/zoneinfo/Europe/Paris\n2027-03-04 05")
        self.guest("system-config set time automatic=on")
        self.guest("systemctl is-active systemd-timesyncd")
        self.guest("system-config set language language=fr_FR.UTF-8 keyboard=fr")
        self.same("grep LANG= /etc/locale.conf; grep KEYMAP= /etc/vconsole.conf", "LANG=fr_FR.UTF-8\nKEYMAP=fr")
        self.guest("system-config undo")
        self.same("grep LANG= /etc/locale.conf; grep KEYMAP= /etc/vconsole.conf", "LANG=en_US.UTF-8\nKEYMAP=us")
        self.fails("system-config set language keyboard=nonsense", "not one of the choices")
        self.guest("system-config set machine name=cellar")
        self.same("hostnamectl hostname", "cellar")

    def users(self):
        self.step("users, and who may change settings")
        self.guest("printf 'eve pass 1\\n' | system-config do users add name=eve 'full_name=Eve E' password=-")
        self.same("id -nG eve; getent passwd eve | cut -d: -f5", "eve\nEve E")
        self.fails(f"system-config set users/users/{USER} admin=off", "only administrator")
        self.fails("system-config do users add name=bad password=secret", "command line")
        # An administrator approves with their own password; a wrong one changes nothing.
        self.terminal(USER, "system-config set time zone=Asia/Tokyo", [["Password for " + USER, PASSWORD + "\n"]])
        self.same("readlink -f /etc/localtime", "/usr/share/zoneinfo/Asia/Tokyo")
        self.terminal(USER, "system-config set time zone=UTC", [["Password for " + USER, "wrong\n"]] + [["That was not right", "wrong\n"]] * 2, code=1)
        # Another user is asked for the administrator's.
        self.terminal("eve", "system-config set time zone=UTC", [["Password for " + USER, "eve pass 1\n"], ["account is locked", "\x03"]], code=1)
        self.same("readlink -f /etc/localtime", "/usr/share/zoneinfo/Asia/Tokyo")
        self.guest("faillock --user " + USER + " --reset")  # as ten minutes of waiting does
        # Without a terminal there is nobody to ask, and no way around it.
        self.fails("runuser -u eve -- system-config set time zone=UTC </dev/null", "")
        self.same("readlink -f /etc/localtime", "/usr/share/zoneinfo/Asia/Tokyo")
        self.same("runuser -u eve -- system-config show time >/dev/null && echo reads", "reads")
        # Not while that user is logged in; right after logging out is fine.
        self.guest("systemd-run --quiet --unit eve-login -p PAMName=login -p User=eve sleep 300 && sleep 1")
        self.fails("system-config --yes do users/users/eve remove files=on", "is logged in")
        self.guest("systemctl stop eve-login")
        self.guest("system-config --yes do users/users/eve remove files=on && ! getent passwd eve && test ! -e /home/eve")

    def network(self):
        self.step("a network change nobody confirms is reversed")
        link = self.guest("ls /sys/class/net | grep -v lo").decode().split()[0]
        manual = f"system-config set network/links/{link} method=manual address=192.0.2.5/24 gateway=192.0.2.1 dns=192.0.2.53"
        self.guest(manual)
        self.guest(f"ip -4 address show {link} | grep -q 192.0.2.5/24")
        self.fails("system-config set network/links/" + link + " method=off", "first keep or undo")
        self.guest(f"for i in $(seq 90); do ip -4 address show {link} | grep -q 10.0.2 && exit 0; sleep 1; done; exit 1", 120)
        self.guest(f"! ip -4 address show {link} | grep -q 192.0.2.5 && getent ahosts archive.archlinux.org")
        self.step("also when the service dies in the meantime")
        self.guest(manual + " && systemctl kill --signal=KILL system-configd && sleep 2 && systemctl is-active system-configd")
        self.guest(f"for i in $(seq 90); do ip -4 address show {link} | grep -q 10.0.2 && exit 0; sleep 1; done; exit 1", 120)
        self.step("kept, edited by hand, and undone")
        self.guest(manual + " && system-config keep")
        self.guest(f"echo '# mine' >> /etc/systemd/network/00-system-config-{link}.network")
        self.fails(f"system-config set network/links/{link} dns=192.0.2.54", "outside this tool")
        self.guest(f"system-config --yes --replace set network/links/{link} method=automatic")
        self.guest(f"for i in $(seq 30); do ip -4 address show {link} | grep -q 10.0.2 && exit 0; sleep 1; done; exit 1")

    def wifi(self):
        self.step("Wi-Fi, on simulated radios")
        # iwd replaces each new radio's interface, and sometimes loses one to a race. The
        # names count up with every try.
        radios = self.guest("for try in 1 2 3 4 5; do modprobe mac80211_hwsim radios=2; sleep 4; "
                            "found=$(iwctl device list | grep -o 'wlan[0-9]*' | sort -V | xargs); "
                            "[ $(wc -w <<<$found) = 2 ] && echo $found && exit 0; modprobe -r mac80211_hwsim; sleep 2; done; exit 1")
        station, point = radios.decode().split()
        self.guest(f"iwctl device {point} set-property Mode ap && sleep 1 && iwctl ap {point} start Attic 'network pass' && sleep 2")
        self.guest("system-config do network/wifi search; system-config show network/wifi | grep -q Attic")
        self.fails("echo 'wrong pass' | system-config do network/wifi/Attic join password=-", "password may be wrong")
        self.guest("echo 'network pass' | system-config do network/wifi/Attic join password=-")
        self.guest(f"iwctl station {station} show | grep -q 'Connected network.*Attic'")
        assert b"network pass" not in self.guest("cat /var/lib/system-config/*.json; journalctl -b -u system-configd; system-config show network; system-config history")
        self.guest("system-config undo && ! iwctl known-networks list | grep -q Attic")
        self.guest("system-config set network/radio on=off && system-config set network/radio on=on")
        self.guest("modprobe -r mac80211_hwsim")

    def rest(self):
        self.step("firewall, remote login, services, power, extra packages")
        self.guest("system-config do firewall add name=web ports=8000-8010 protocol=tcp && nft list table inet system_config | grep -q 'dport 8000-8010'")
        self.guest("system-config --yes set firewall/protection ssh=on && systemctl is-active sshd && nft list table inet system_config | grep -q 'tcp dport 22'")
        self.guest("system-config --yes set firewall/protection ssh=off && ! systemctl is-active sshd")
        self.guest("system-config do services/services/udisks2.service stop 2>/dev/null; system-config show services | grep -q 'Start with the machine'")
        self.guest("system-config set power lid=ignore && busctl get-property org.freedesktop.login1 /org/freedesktop/login1 org.freedesktop.login1.Manager HandleLidSwitch | grep -q ignore")
        self.guest("system-config do updates add name=tree && grep -qx tree /etc/baseline/extra-packages.txt && system-config undo && ! grep -qx tree /etc/baseline/extra-packages.txt")
        self.step("save the setup, change the machine, bring it back")
        self.guest("cd /tmp && system-config export setup.json && system-config set time zone=UTC && system-config do firewall/allowed/web remove && system-config --yes import setup.json")
        self.same("readlink -f /etc/localtime; nft list table inet system_config | grep -c 8000-8010", "/usr/share/zoneinfo/Asia/Tokyo\n1")

    def window(self):
        self.step("the settings window on the console, as an ordinary administrator")
        self.guest("systemctl restart getty@tty1 && sleep 2")
        self.see("login:")
        self.type(USER + "\n")
        self.see("Password")
        self.type(PASSWORD + "\n")
        time.sleep(3)
        self.type("system-config-tui\n")
        self.see("This machine")
        self.see("cellar")
        self.screen("settings")
        self.key("ret"), self.key("ret")
        self.see("Apply")
        self.key("ctrl", "u")
        self.type("roof")
        self.key("ctrl", "s")
        self.see("Password for " + USER)
        self.screen("approval")
        self.type(PASSWORD + "\n")
        self.see("roof")
        self.same("hostnamectl hostname", "roof")
        for i in range(13):
            self.key("esc"), self.key("down")
            time.sleep(2)
            self.screen(f"area-{i + 1}")
        self.key("f2")
        self.see("Changes: Enter undoes one")
        self.screen("changes")
        self.key("esc"), self.key("f10")

    def restart(self):
        self.step("settings survive a restart")
        self.vm.stop()
        self.vm.start()
        self.vm.wait(420)
        self.same("hostnamectl hostname; readlink -f /etc/localtime", "roof\n/usr/share/zoneinfo/Asia/Tokyo")
        self.guest("nft list table inet system_config | grep -q 'dport 8000-8010'")
        self.guest("system-config history | grep -q roof")
        self.same("systemctl --failed --plain --no-legend", "")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--iso")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--distro", type=Path, help="the definition file the image was built with")
    parser.add_argument("--only", nargs="*", help="run these steps on an installed test machine that is running")
    args = parser.parse_args()
    test = Settings(args.out, args.distro)
    steps = ["install", "basics", "users", "network", "wifi", "rest", "window", "restart"]
    if args.only is None:
        test.vm.create(args.iso, "64G", "6G", 4)
        test.vm.wait(300)
    for name in steps if args.only is None else args.only:
        getattr(test, name)()
    print("settings-e2e: passed")
    if args.only is None:
        test.vm.stop()


if __name__ == "__main__":
    main()
