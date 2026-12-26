"""Exercise the installed debug APK and Keystore on the disposable offline AVD."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
import secrets
import subprocess
import threading
from xml.etree import ElementTree


def adb(*args):
    return subprocess.check_output(["adb", *args], text=True, timeout=15)


def find(description, predicate):
    for _ in range(6):
        xml = adb("exec-out", "uiautomator", "dump", "/dev/tty")
        if "</hierarchy>" not in xml:
            continue
        for node in ElementTree.fromstring(xml.split("</hierarchy>")[0] + "</hierarchy>").iter("node"):
            if node.get("package") == "io.aoagents.android.debug" and predicate(node.attrib):
                return node.attrib
    raise RuntimeError("Missing " + description)


def text(value):
    return find(value, lambda node: value.lower() in node["text"].lower())


def pairing_button(enabled):
    state = "enabled" if enabled else "disabled"
    return find(state + " pairing button", lambda n: n["class"] == "android.widget.Button" and
                n["text"] == "Continue to pairing code" and n["enabled"] == str(enabled).lower())


def tap(node):
    left, top, right, bottom = map(int, re.findall(r"\d+", node["bounds"]))
    adb("shell", "input", "tap", str((left + right) // 2), str((top + bottom) // 2))


def type_value(value):
    # Never put even ephemeral fixture credentials in command arguments.
    subprocess.run(["adb", "shell"], input="input text " + value + "\n",
                   text=True, check=True, timeout=10, stdout=subprocess.DEVNULL)


def key(name):
    adb("shell", "input", "keyevent", name)


code = secrets.token_hex(4)
token = "aod_" + secrets.token_hex(32)
registrations = 0
health_checks = 0


class Listener(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def reply(self, http_status, **data):
        body = json.dumps(data).encode()
        self.send_response(http_status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        global health_checks
        bearer = self.headers.get("Authorization")
        if self.path == "/api/v1/identity" and not bearer:
            return self.reply(200, hostId="isolated", apiVersion=1)
        if self.path != "/healthz":
            return self.reply(404)
        if not bearer:
            return self.reply(401, code="BAD_PASSWORD")
        if bearer != "Bearer " + token or self.headers.get("X-AO-Expected-Host-ID") != "isolated":
            return self.reply(403)
        health_checks += 1
        if health_checks == 1:
            return self.reply(503)
        self.reply(200, status="ok", service="agent-orchestrator-daemon", pid=1)

    def do_POST(self):
        global registrations
        registrations += 1
        body = self.rfile.read(int(self.headers["Content-Length"]))
        if (self.path != "/api/v1/remote-host/devices" or registrations != 1 or
                self.headers.get("Authorization") != "Bearer " + code or
                self.headers.get("X-AO-Expected-Host-ID") != "isolated" or
                json.loads(body).get("platform") != "android"):
            return self.reply(401)
        self.reply(200, hostId="isolated", deviceId="test", token=token, credential="pairing-code")


if not re.fullmatch(r"emulator-\d+", os.getenv("ANDROID_SERIAL", "")) or adb("shell", "getprop", "ro.kernel.qemu").strip() != "1":
    raise RuntimeError("Expected an isolated emulator")

with ThreadingHTTPServer(("127.0.0.1", 0), Listener) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = adb("reverse", "tcp:0", "tcp:" + str(server.server_port)).strip()
    try:
        tap(find("Host name", lambda n: n["class"] == "android.widget.EditText"))
        # Wait for WebView to transfer focus before injecting the first keystroke.
        find("focused host name", lambda n: n["class"] == "android.widget.EditText" and n["focused"] == "true")
        type_value("fixture")
        find("entered host name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixture")
        key("TAB")
        find("focused address", lambda n: n["class"] == "android.widget.EditText" and
             n["focused"] == "true" and not n["text"])
        address = "127.0.0.1:" + port
        type_value(address)
        find("entered fixture address", lambda n: n["class"] == "android.widget.EditText" and n["text"] == address)

        # WebView inserts the trust checkbox only after React processes the address.
        # Use accessibility bounds instead of racing that render with Tab/Space/Enter.
        key("TAB")
        # WebView 124 can report checked=false even after checking the box.
        # Observe the form's consent gate instead of relying on that flag.
        pairing_button(False)
        tap(find("HTTP consent", lambda n: n["class"] == "android.widget.CheckBox"))
        tap(pairing_button(True))
        find("focused native password field", lambda n: n["class"] == "android.widget.EditText" and
             n["password"] == "true" and n["focused"] == "true")
        type_value(code)
        key("ENTER")
        text("Pairing saved")
        adb("shell", "am", "start", "-W", "-S", "-n",
            "io.aoagents.android.debug/io.aoagents.android.MainActivity")
        text("Verified")
        if registrations != 1 or health_checks != 2:
            raise RuntimeError("Unexpected registration or health check count")
        print("Independent pairing survived failed health and cold restart")
        tap(text("Pair another host"))
        text("Pair a host")
        key("BACK")
        text("Pair another host")
        tap(find("Host settings label", lambda n: "Settings for fixture" in (n["text"] + n["content-desc"])))
        tap(text("Forget host"))
        text("Forget on this phone")
        key("BACK")
        tap(text("Forget host"))
        tap(text("Forget on this phone"))
        text("Pair a host")
        print("Android Back dismissed confirmation and last-host removal returned to pairing")
    finally:
        adb("reverse", "--remove", "tcp:" + port)
        server.shutdown()
