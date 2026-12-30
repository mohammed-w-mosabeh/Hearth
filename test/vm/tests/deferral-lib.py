#!/usr/bin/env python3
"""Stand-ins for the deferral test (test/vm/tests/deferral.sh).

  deferral-lib.py docker URL   an Engine on /run/docker.sock whose pull
                               downloads URL, from docker.service's cgroup
  deferral-lib.py session LOG  desktop notifications and Sayl's queue on the
                               user's bus; every call is a line in LOG
"""
import json, os, socketserver, sys, urllib.request
from http.server import BaseHTTPRequestHandler


def docker(url):
    class H(BaseHTTPRequestHandler):
        def address_string(self): return "unix"
        def log_message(self, *a): pass
        def answer(self, code, body):
            self.send_response(code)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        def do_GET(self):
            self.answer(200, b'{"Version":"fake","ApiVersion":"1.44"}' if self.path.endswith("/version") else b"[]")
        def do_POST(self):
            self.rfile.read(int(self.headers.get("Content-Length") or 0))
            try:
                n = len(urllib.request.urlopen(url, timeout=6).read())
                line = {"status": f"Downloaded {n}"}
            except OSError as e:
                line = {"error": f"no route: {e}", "errorDetail": {"message": str(e)}}
            with open("/run/pulls.log", "a") as f: f.write(self.path + " " + json.dumps(line) + "\n")
            self.answer(200, (json.dumps(line) + "\n").encode())
    if os.path.exists("/run/docker.sock"): os.unlink("/run/docker.sock")
    class S(socketserver.ThreadingMixIn, socketserver.UnixStreamServer): daemon_threads = True
    S("/run/docker.sock", H).serve_forever()


def session(log):
    import dbus, dbus.service
    from dbus.mainloop.glib import DBusGMainLoop
    from gi.repository import GLib
    DBusGMainLoop(set_as_default=True)
    bus = dbus.SessionBus()
    def note(*a):
        with open(log, "a") as f: f.write(" ".join(map(str, a)).replace("\n", " ") + "\n")
    class Notify(dbus.service.Object):
        @dbus.service.method("org.freedesktop.Notifications", in_signature="susssasa{sv}i", out_signature="u")
        def Notify(self, app, rid, icon, title, body, actions, hints, ms): note("notify", title, "|", body); return 1
        @dbus.service.method("org.freedesktop.Notifications", out_signature="as")
        def GetCapabilities(self): return ["body"]
    class Sayl(dbus.service.Object):
        @dbus.service.method("org.sayl.Queue")
        def Pause(self): note("sayl Pause")
        @dbus.service.method("org.sayl.Queue")
        def Resume(self): note("sayl Resume")
    keep = [dbus.service.BusName(n, bus) for n in ("org.freedesktop.Notifications", "org.sayl.Queue")]
    keep += [Notify(bus, "/org/freedesktop/Notifications"), Sayl(bus, "/org/sayl/Queue")]
    GLib.MainLoop().run()


{"docker": docker, "session": session}[sys.argv[1]](sys.argv[2])
