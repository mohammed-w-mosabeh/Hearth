"""Types at the console of the VM for full.sh: the boot menu, recovery mode and
hearth-rescue, and cuts the power once in the middle of a restore.

    full.py SERIAL_SOCKET MONITOR_SOCKET
"""
import re
import socket
import sys
import time


def dial(path):
    s = socket.socket(socket.AF_UNIX)
    for _ in range(100):
        try:
            s.connect(path)
            return s
        except OSError:
            time.sleep(0.1)
    raise SystemExit("driver: no " + path)


tty, monitor = dial(sys.argv[1]), dial(sys.argv[2])
seen = b""


def expect(*what):
    """Waits for one of the texts and returns it; what came before is gone."""
    global seen
    while True:
        found = [m for m in (re.search(w, seen) for w in what) if m]
        if found:
            m = min(found, key=lambda m: m.start())
            seen = seen[m.end():]
            return m.group(0)
        b = tty.recv(4096)
        if not b:
            raise SystemExit(0)  # the VM is off
        seen += b


def send(text, wait=0.7):
    time.sleep(wait)
    tty.sendall(text)


def say(text):
    print("driver: " + text, flush=True)


def menu(down, submenu=None):
    """Chooses an entry of GRUB's menu, already on the screen."""
    for _ in range(down):
        send(b"\x1b[B", 0.4)
    send(b"\r")
    if submenu is not None:
        time.sleep(4)
        menu(submenu)


point, then, finish = b"", b"normal", False
while True:
    got = expect(rb"VMT-POINT \S*\s", rb"VMT-NEXT \w+\s", rb"GNU GRUB", rb"Hearth rescue|HEARTH RESCUE")
    if got.startswith(b"VMT-POINT"):
        point = got.split()[1]
    elif got.startswith(b"VMT-NEXT"):
        then = got.split()[1]
    elif got == b"GNU GRUB":
        time.sleep(3)
        say("boot menu: " + then.decode())
        if then == b"normal":
            menu(0)
        elif then == b"recovery":
            menu(1, 1)
            expect(rb"root password[^\n]*\n[^\n]*:|root password for maintenance|Give root password")
            say("recovery mode asks for the password")
            send(b"rescue-me\r", 3)
            expect(rb"[#] ?$", rb"root@[^\n]*#")
            send(b"hearth-rescue restore " + point + b"\r", 2)
            expect(rb"Type YES in capital letters[^\n]*:")
            send(b"YES\r")
            expect(rb"Done: \d+ files")
            say("hearth-rescue is done")
            expect(rb"Type YES in capital letters[^\n]*:")
            then = b"normal"
            send(b"YES\r")
        elif then == b"rescue":
            menu(9)
            expect(rb"HEARTH RESCUE")
            say("hearth-rescue runs in place of the system")
            if finish:
                expect(rb"4  Finish the restore")
                say("it offers to finish")
                expect(rb"press Enter:")
                send(b"4\r")
            else:
                expect(rb"press Enter:")
                send(b"1\r")
                expect(rb"Which one[^\n]*:")
                send(point + b"\r")
            expect(rb"Type YES in capital letters[^\n]*:")
            send(b"YES\r")
            if not finish:
                while True:
                    m = re.match(rb"(\d+) (MB) of (\d+) MB", expect(rb"\d+ MB of \d+ MB", rb"Done: \d+ files"))
                    if m is None:
                        say("FAIL: it was done before the power could be cut")
                        break
                    if int(m[1]) * 5 >= int(m[3]):
                        say("power cut at " + m[0].decode())
                        break
                monitor.sendall(b"system_reset\n")
                finish = True
                continue
            say("finished: " + expect(rb"Done: \d+ files").decode())
            expect(rb"Press Enter to go back")
            send(b"\r")
            expect(rb"press Enter:")
            then = b"normal"
            send(b"5\r")
