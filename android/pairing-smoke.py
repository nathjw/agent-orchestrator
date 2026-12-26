"""Exercise the installed debug APK and Keystore on the disposable offline AVD."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
import secrets
import subprocess
import sys
import threading
from xml.etree import ElementTree


adaptive = sys.argv[1:] == ["--adaptive"]
package = "io.aoagents.android.fixture" if adaptive else "io.aoagents.android.debug"
component = package + "/io.aoagents.android.MainActivity"


def adb(*args):
    return subprocess.check_output(["adb", *args], text=True, timeout=15)


def find(description, predicate):
    for _ in range(6):
        xml = adb("exec-out", "uiautomator", "dump", "/dev/tty")
        if "</hierarchy>" not in xml:
            continue
        for node in ElementTree.fromstring(xml.split("</hierarchy>")[0] + "</hierarchy>").iter("node"):
            if node.get("package") == package and predicate(node.attrib):
                return node.attrib
    # Fixed accessibility markers only. Never print the tree or form values.
    for marker in ("Pair a host", "Paired hosts", "Discard changes?", "Host settings", "Starting…",
                   "Tune map contrast", "Reply to lead", "Maps · 1 draft", "Maps · Draft",
                   "Hide list", "Show list", "Edit brief", "Edit work item", "Test separating fold"):
        if marker in xml:
            print("Visible screen marker:", marker)
    raise RuntimeError("Missing " + description)


def text(value):
    return find(value, lambda node: value.lower() in (node["text"] + node["content-desc"]).lower())


def button(label):
    # A task title may also be a heading or part of another button's name.
    return find(label + " button", lambda n: n["class"] == "android.widget.Button" and
                label in (n["text"], n["content-desc"]) and n["enabled"] == "true")


def pairing_button(enabled):
    state = "enabled" if enabled else "disabled"
    return find(state + " pairing button", lambda n: n["class"] == "android.widget.Button" and
                n["text"] == "Continue to pairing code" and n["enabled"] == str(enabled).lower())


def bounds(node):
    return list(map(int, re.findall(r"-?\d+", node["bounds"])))


def tap(node):
    left, top, right, bottom = bounds(node)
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

def check_adaptive():
    # The AVD's physical width is 1080 pixels. Use actual Android configuration
    # changes and WebView accessibility nodes, without enabling inspection.
    tap(text("Compare tile providers"))
    tap(text("Results"))
    text("Offline map coverage")
    adb("shell", "wm", "size", "2260x2400")
    tap(text("Beside chat"))
    text("Reply to lead")
    def field(node):
        return node["class"] == "android.widget.EditText"

    tap(find("reply", field))
    find("focused reply", lambda n: field(n) and n["focused"] == "true")
    type_value("CheckRoute")
    find("edited reply", lambda n: field(n) and n["text"] == "CheckRoute")
    key("DPAD_LEFT")
    adb("shell", "wm", "size", "1440x2110")
    find("split window reply", lambda n: field(n) and n["text"] == "CheckRoute")
    adb("shell", "wm", "size", "reset")
    find("folded reply", lambda n: field(n) and n["text"] == "CheckRoute")
    adb("shell", "wm", "size", "2260x2400")
    adb("shell", "settings", "put", "system", "font_scale", "1.5")
    find("large type reply", lambda n: field(n) and n["text"] == "CheckRoute")
    adb("shell", "settings", "put", "system", "font_scale", "1.0")
    text("Offline map coverage")
    adb("shell", "am", "start", "-W", "-S", "-n", component)
    find("restored draft", lambda n: field(n) and n["text"] == "CheckRoute" and n["focused"] == "true")
    type_value("X")
    find("restored cursor", lambda n: field(n) and n["text"] == "CheckRoutXe")
    # Move focus off the keyboard before testing app navigation.
    tap(text("Offline map coverage"))
    key("BACK")
    text("Beside chat")
    key("BACK")
    # In two panes the list is already visible beside the task. Fold first
    # so that seeing the list proves Back actually left the conversation.
    adb("shell", "wm", "size", "reset")
    find("compact chat", lambda n: field(n) and n["text"] == "CheckRoutXe" and bounds(n)[2] <= 1080)
    key("BACK")
    text("Tune map contrast")
    tap(button("Queue"))
    # Tasks also contains "Retry interrupted downloads". Wait for Queue's
    # own content before looking up the row in the WebView accessibility tree.
    text("Maps · 1 draft")
    tap(button("Retry interrupted downloads"))
    text("Maps · Draft")
    # Wait for the detail pane's wide-layout control, then exercise both
    # states. The list caption alone does not establish which layout is active.
    adb("shell", "wm", "size", "2260x2400")
    tap(button("Hide list"))
    tap(button("Show list"))
    queue = button("Retry interrupted downloads")
    edit = button("Edit brief")
    if bounds(edit)[0] <= bounds(queue)[2]:
        raise RuntimeError("Expected queue detail beside the draft list")
    tap(edit)
    text("Edit work item")
    adb("shell", "wm", "size", "960x1040")
    text("Edit work item")
    key("BACK")
    # The Edit button can be below the fold in a short detail pane.
    adb("shell", "wm", "size", "reset")
    button("Edit brief")
    tap(button("More"))
    adb("shell", "wm", "size", "2260x2400")
    find("expanded navigation", lambda n: "Queue" in (n["text"], n["content-desc"]) and bounds(n)[2] > 1400)
    tap(button("Test separating fold"))
    tap(button("Tasks"))
    tap(text("Compare tile providers"))
    text("Reply to lead")
    if bounds(text("Tune map contrast"))[2] > 1090 or bounds(text("Reply to lead"))[0] < 1170:
        raise RuntimeError("Control under separating hinge")
    if registrations != 1 or health_checks != 1:
        raise RuntimeError("Unexpected network action on layout change")
    print("Adaptive comparison, typing, font scale, process restart and Android Back passed")


# Exercise app Back with the AVD hardware keyboard, without an IME consuming it first.
adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "0")
if adaptive:
    adb("install", "-r", "app/build/outputs/apk/fixture/app-fixture.apk")
    adb("shell", "am", "start", "-W", "-S", "-n", component)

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
        adb("shell", "am", "start", "-W", "-S", "-n", component)
        if adaptive:
            check_adaptive()
            sys.exit(0)
        text("Verified")
        if registrations != 1 or health_checks != 2:
            raise RuntimeError("Unexpected registration or health check count")
        print("Independent pairing survived failed health and cold restart")
        tap(text("Pair another host"))
        text("Pair a host")
        key("BACK")
        text("Pair another host")
        tap(find("Host settings label", lambda n: "Settings for fixture" in (n["text"] + n["content-desc"])))
        tap(find("paired name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixture"))
        find("focused name", lambda n: n["class"] == "android.widget.EditText" and n["focused"] == "true")
        key("MOVE_END")
        type_value("edit")
        find("edited name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixtureedit")
        adb("shell", "am", "start", "-W", "-S", "-n", component)
        find("recovered name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixtureedit")
        text("Verified")
        key("BACK")
        tap(find("discard button", lambda n: "Discard" in (n["text"], n["content-desc"])))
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
