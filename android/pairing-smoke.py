"""Exercise the installed APK and Keystore on the disposable offline AVD."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from http.client import HTTPConnection, RemoteDisconnected
from tempfile import TemporaryDirectory
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import threading
import time
import zipfile
import zlib
from urllib.parse import parse_qs, urlsplit
from xml.etree import ElementTree


downloads = sys.argv[1:] == ["--downloads"]
media_only = sys.argv[1:] == ["--media"]
html_only = sys.argv[1:] == ["--html"]
adaptive = html_only or downloads or media_only or sys.argv[1:] == ["--adaptive"]
upgrade = len(sys.argv) == 3 and sys.argv[1] == "--upgrade"
variant = "candidate" if upgrade else "fixture" if adaptive else "debug"
package = "io.aoagents.android." + variant
component = package + "/io.aoagents.android.MainActivity"


def adb(*args):
    return subprocess.check_output(["adb", *args], text=True, timeout=15)


def has_text(node, value):
    return value.lower() in (node["text"] + node["content-desc"]).lower()


def find(description, predicate, *, index=0, visible=(), attempts=6, interval=0, recover_window=None, **expected):
    absent = 0
    for attempt in range(attempts):
        if attempt and interval:
            time.sleep(interval)
        xml = adb("exec-out", "uiautomator", "dump", "/dev/tty")
        nodes = []
        if "</hierarchy>" in xml:
            tree = ElementTree.fromstring(xml.split("</hierarchy>")[0] + "</hierarchy>")
            nodes = [node.attrib for node in tree.iter("node") if node.get("package") == package]
        if not nodes:
            absent += 1
            if recover_window and absent == 3 and attempt + 1 < attempts:
                recover_window()
                absent = 0
            continue
        absent = 0
        # Check the current screen and the next target together, always fresh after an action.
        if not all(any(has_text(node, label) for node in nodes) for label in visible):
            continue
        matches = [node for node in nodes if predicate(node)]
        if len(matches) > index and all(matches[index].get(k) == v for k, v in expected.items()):
            return matches[index]
    # Fixed accessibility markers only. Never print the tree or form values.
    for marker in (package, "android.webkit.WebView", "Pair a host", "No host paired.", "Couldn’t start", "Try again", "com.android.systemui",
                   "Paired hosts", "Discard changes?", "Host settings", "Starting…",
                   "Needs you · 0?", "Needs you · 0+", "Needs you · 0", "Needs you · 1", "Last known", "Workflow decision", "Activity ·",
                   "Lab 0", "Manage hosts", "Offline", "Verified", "Refresh Inbox", "Tasks", "Queue"):
        if marker in xml:
            print("Visible screen marker:", marker)
    raise RuntimeError("Missing " + " with ".join((description, *visible)))


def text(value, *, visible=(), attempts=6, interval=0):
    return find(value, lambda node: has_text(node, value), visible=visible, attempts=attempts, interval=interval)


def control(label, *, visible=()):
    return find(label, lambda n: n["class"] == "android.widget.Button" and
                label in (n["text"], n["content-desc"]), visible=visible)


def destination(label, *, visible=()):
    tap(control("Menu", visible=visible))
    tap(find(label, lambda n: n["class"] == "android.widget.Button" and
             any(value == label or value.startswith(label + " · ") for value in (n["text"], n["content-desc"]))))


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


def background():
    key("HOME")
    launcher = adb("exec-out", "uiautomator", "dump", "/dev/tty")
    if 'package="' + package + '"' in launcher:
        raise RuntimeError("App still foreground")


code = secrets.token_hex(4)
token = "aod_" + secrets.token_hex(32)
registrations = 0
health_checks = 0
online = threading.Event()
check_health = threading.Event()
check_health.set()
identity_changed = threading.Event()
changed = threading.Event()
ready = threading.Event()
conversation_read = threading.Event()
photo = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
change_photo = photo
if downloads:
    from media_fixture import chart
    photo = chart(17 * 1024 * 1024)
    # A lossless 6000 x 6000 WebP exceeds the isolated decoder's 32 MP limit.
    webp = zlib.decompress(base64.b64decode(
        "eJwL8nRzm8DKwBDu6hQQFmDh0wxk6+dfv83KLiD4l3/aBIWD/5/3Ck78xbTA4///YJf/whoC9f8DXZb8+/1+/38I8f3+fyTe7/f1//9+vz9KjBKjxCgxSpBBmDAyAABSybkc"))
    webp_key = hashlib.sha256(f"{hashlib.sha256(webp).hexdigest()}:Map.webp:image/webp".encode()).hexdigest()
document = b"Original field notes\n\x00"
document_hash = hashlib.sha256(document).hexdigest()
document_key = hashlib.sha256(f"{document_hash}:Brief.bin:application/octet-stream".encode()).hexdigest()
photo_hash = hashlib.sha256(photo).hexdigest()
photo_key = hashlib.sha256(f"{photo_hash}:Map.png:image/png".encode()).hexdigest()
compacted = threading.Event()
reply_writes = []
reply_path = ".ao/attachments/attachment-1.jpg"


# Only the paired adaptive test serves this report. Script after the complete
# dataset exercises the pinned binary route well past either JSON/text limit.
report = b""
report_versions = {}
report_hashes = {}
report_reads = []
report_phase = None
change_files = {"Trail.txt": "Café 🏔\r\n".encode() + b"x" * 8000, "Base.png": change_photo}
artifacts = {}
artifact_reads = []
leak = threading.Event()


def illustrated_report(version, size, image):
    # Real embedded charts occupy the body. The final script checks decoding
    # and supplies a visible, version-specific end marker in the isolated page.
    start = b"""<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{margin:5%;font:16px/1.5 system-ui;background:#11171b;color:#f2f8f7}
small,footer{color:#94e8cd;font-weight:bold}p{color:#c4d2df}
section{display:flex;overflow:auto;gap:16px}img{width:100%;flex:none;object-fit:cover;height:34vh;border-radius:16px}
footer{margin-top:24px;padding:16px 0;border-top:1px solid #354247}</style>
<small>RIVER ATLAS &nbsp; / &nbsp; FIELD NOTES</small><h1>Creek crossings</h1>
<p>Survey stations along the western approach. Swipe to compare survey maps.</p><section>"""
    chart = b'<img alt="Survey map" src="data:image/png;base64,' + base64.b64encode(image) + b'">'
    end = f"""</section><footer></footer><script>
onload = () => {{
  if ([...document.images].every(i => i.naturalWidth === 2248))
    document.querySelector('footer').textContent = 'End of survey v{version} / {size} bytes';
}};
</script>""".encode()
    count, padding = divmod(size - len(start) - len(end), len(chart))
    assert count > 0
    return start + chart * count + b" " * padding + end


def interactive_report(port):
    values = ",".join(str(i) for i in range(400000))
    return ("""<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font:16px/1.5 system-ui;margin:24px;background:#13212c;color:white}
button{min-height:48px;padding:0 20px;border-radius:24px;background:#94e8cd;color:#13212c;font:inherit;border:none}
a{color:#97cffa}footer{margin-top:110vh}section{height:130px;display:flex;align-items:end;gap:6px;margin:24px 0}
i{flex:1;background:#94e8cd;border-radius:5px 5px 0 0}</style>
<small>River Atlas / field survey</small><h2>North bridge open</h2>
<p>Follow the marked western approach. The ford is still underwater.</p>
<p id="result" role="status">Waiting</p>
<section></section><button id="chart">Change chart</button>
<a href="http://127.0.0.1:PORT/forbidden">Leave report</a>
<img id="dot" src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=">
<footer>Last crossing</footer>
<script>const samples = [""" + values + """];
window.onload = async () => {
  const blocked = async url => {try {await fetch(url);return false} catch {return true}};
  const result = document.querySelector('#result');
  if (self.origin !== 'null' || window.aoData || window.aoDownloads || window.aoDocuments || window.aoBootstrap || window.aoDrafts ||
      window.RTCPeerConnection || window.webkitRTCPeerConnection || window.open('about:blank') ||
      !document.querySelector('#dot').naturalWidth) return;
  try {localStorage.setItem('x','1'); return} catch {}
  for (const url of ['http://127.0.0.1:PORT/forbidden','sibling.json','https://appassets.androidplatform.net/index.html',
                     'file:///android_asset/index.html', 'content://example.invalid/test']) if (!await blocked(url)) return;
  const download = document.createElement('a');
  download.download = 'untrusted.html';
  download.href = 'data:text/html,untrusted';
  download.click();
  result.textContent = 'Isolated chart ready';
  const draw = offset => document.querySelector('section').replaceChildren(...samples.slice(offset, offset + 9).map(n => {
    const bar = document.createElement('i');
    bar.style.height = 30 + n * 47 % 100 + 'px';
    return bar;
  }));
  draw(0);
  let count = 0;
  document.querySelector('#chart').onclick = () => {draw(12); result.textContent = 'Crossings ' + samples.length + ' count ' + ++count};
};
</script>""").replace("PORT", port).encode()


# The closed worker and standalone chat belong to the disposable debug pairing fixture.
chat_name = "Packing checklist"
closed = dict(taskId="lab-3", epoch=1, lifecycle="completed", revision=4, completionReason="accepted")
started = threading.Event()
restarted = threading.Event()
completed_revision = "c" * 64
agent_revision = "a" * 64
current_revision = completed_revision

# Model a paired older host that ignores the compact and standalone filters.
inventory = [dict(id=f"artifact-{i:04}", name=f"report-{i:04}.html", kind="html", registered=True,
                  path=f"field-surveys/northern-creek-crossings/report-{i:04}.html", size=16384, sha256="a" * 64,
                  updatedAt="2026-01-02T00:00:00Z", rawUrl=f"https://example.invalid/reports/report-{i:04}.html?raw=true",
                  previewUrl=f"https://example.invalid/reports/report-{i:04}.html") for i in range(1380)]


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
        global health_checks, report, report_versions
        if self.path == "/forbidden":
            leak.set()
            return self.reply(403)
        bearer = self.headers.get("Authorization")
        if self.path == "/api/v1/identity" and not bearer:
            return self.reply(200, hostId="replacement" if identity_changed.is_set() else "isolated", apiVersion=1)
        if self.path == "/healthz" and not bearer:
            return self.reply(401, code="BAD_PASSWORD")
        if bearer != "Bearer " + token or self.headers.get("X-AO-Expected-Host-ID") != "isolated":
            return self.reply(403)
        if self.path == "/api/v1/events?after=latest":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.close_connection = True
            self.wfile.write(b"id: 0\nevent: cursor\ndata: {}\n\n")
            if not (adaptive and report) and ready.wait(30):
                changed.set()
                self.wfile.write(b'id: 1\nevent: session_updated\ndata: {"seq":1,"type":"session_updated","projectId":"lab"}\n\n')
            # Keep the paired session writable through the real keyboard journey.
            for _ in range(18):
                threading.Event().wait(10)
                try:
                    self.wfile.write(b"event: heartbeat\ndata: {}\n\n")
                except ConnectionError:
                    break
            return
        if self.path == "/api/v1/projects":
            return self.reply(200, projects=[dict(id="lab", name="Changed project" if changed.is_set() else "First project",
                                                  kind="scratch", folderMissing=False, sessionPrefix="lab", path="")])
        task = dict(id="lab-1", projectId="lab", kind="worker", mode="chat", taskType="planning",
                    createdAt="2026-01-01T00:00:00Z", updatedAt="2026-01-02T00:00:00Z",
                    statusReadiness="ready", status="idle", interactionState="available", prs=[], harness="codex",
                    displayName="Survey creek crossings", taskGroupId="park")
        if report_phase == "HtmlViewerTest#changeDownloads":
            task["taskType"] = "implementation"
            prefix = "/api/v1/sessions/lab-1/"
            file = dict(path="src/Trail.txt", previousPath="Base.png", status="renamed", additions=1,
                        deletions=1, size=len(change_files["Trail.txt"]), binary=False, deleted=False)
            if self.path == prefix + "pr":
                return self.reply(200, sessionId="lab-1", prs=[], linkedPrs=[])
            if self.path == prefix + "workspace/manifest":
                return self.reply(200, sessionId="lab-1", files=[dict(file, fileFingerprint="f" * 64)],
                                  workspaceVersion="a" * 64, compareBaseSha="b" * 40, summary=dict(files=1))
            if self.path == prefix + "workspace/file?path=src%2FTrail.txt":
                return self.reply(200, sessionId="lab-1", **file, fileFingerprint="e" * 64,
                                  compareBaseSha="b" * 40, diff="@@ -1 +1 @@\n-old\n+excerpt")
            if self.path.startswith(prefix + "workspace/file/revision?"):
                query = parse_qs(urlsplit(self.path).query)
                side = query["side"][0]
                before = side == "before"
                name = "Base.png" if before else "Trail.txt"
                data = change_files[name]
                digest = hashlib.sha256(str(len(data)).encode() + b":" + data).hexdigest()
                expected = dict(side=[side], path=[file["path"]], expectedEntryFingerprint=["f" * 64],
                                expectedFileFingerprint=["e" * 64], workspaceVersion=["a" * 64])
                if before:
                    expected["expectedBaseSha"] = ["b" * 40]
                if "expectedRevision" in query:
                    expected["expectedRevision"] = [digest]
                if query != expected:
                    return self.reply(409)
                return self.reply(200, sessionId="lab-1", path=file["path"], side=side, revision=digest,
                                  originalPath=name if before else file["path"], fileFingerprint="e" * 64,
                                  workspaceVersion="a" * 64, exists=True, size=len(data), truncated=False,
                                  binary=before, encoding="base64" if before else "utf-8",
                                  content=base64.b64encode(data).decode() if before else data.decode())
        if variant == "debug":
            returning = dict(task, id="lab-3", taskGroupId="", taskType="implementation", displayName="Check walking times",
                             agentRevision=current_revision,
                             taskLifecycle=closed["lifecycle"], status="idle" if started.is_set() else "exited",
                             activity=dict(state="idle" if started.is_set() else "exited"),
                             interactionState="blocked" if closed["lifecycle"] == "completed" else "available")
            if self.path == "/api/v1/projects/lab/work-queue":
                return self.reply(200, queue=dict(projectId="lab", running=True, revision=1), lanes=[], items=[])
            if self.path == "/api/v1/sessions/lab-3":
                return self.reply(200, session=returning)
            if self.path == "/api/v1/sessions/lab-3/workflow":
                return self.reply(200, task=closed)
            if self.path == "/api/v1/sessions/lab-3/task-agents":
                return self.reply(200, agents=[])
            if self.path == "/api/v1/sessions/lab-3/cost-limit":
                return self.reply(200, taskId="lab-3", revision=1, reached=False, stopPending=False)
            if self.path.startswith("/api/v1/sessions/lab-3/conversation?"):
                return self.reply(200, sessionId="lab-3", conversationId="times", mode="chat", latestSequence=1,
                                  controller="ready" if started.is_set() else "stopped", turns=[], activities=[],
                                  messages=[dict(kind="message", id="old", sequence=1, role="assistant", text="Timing recorded")])
        if adaptive and report:
            path = "Crossings.html"
            fingerprint = report_hashes[max(report_versions)]
            task["artifactFiles"] = [dict(path=path, name=path, kind="html", registered=True, id="crossings",
                                          sha256=fingerprint, size=len(report))]
            for name, data in artifacts.items():
                # The reader shows v2 while the user saves v1 from history.
                history = downloads and name == "Review.md"
                current = b"# Current v2\r\n\r\n" + b"Updated notes.\r\n\r\n" * 7000 if history else data
                digest = hashlib.sha256(current).hexdigest()
                task["artifactFiles"].append(dict(path=name, name=name, kind="file", registered=True, id=name,
                                                  sha256=digest, size=len(current)))
                if self.path == f"/api/v1/sessions/lab-1/artifact-versions?path={name}":
                    rows = [dict(version=1, size=len(data), fileFingerprint=hashlib.sha256(data).hexdigest())]
                    if history:
                        rows.insert(0, dict(version=2, size=len(current), fileFingerprint=digest))
                    return self.reply(200, path=name, versions=rows)
                route = f"/api/v1/sessions/lab-1/preview/files/{name}?source=artifact&raw=true&artifactVersion="
                if self.path == route + "1" or (history and self.path == route + "2"):
                    if self.path == route + "2":
                        data = current
                    digest = hashlib.sha256(data).hexdigest()
                    artifact_reads.append(name)
                    self.send_response(200)
                    self.send_header("ETag", f'"{digest}"')
                    mime = {".zip": "application/zip", ".txt": "text/plain", ".png": "image/png",
                            ".pdf": "application/pdf"}
                    self.send_header("Content-Type", mime.get(Path(name).suffix, "application/octet-stream"))
                    self.send_header("Content-Length", str(len(data)))
                    self.end_headers()
                    if downloads and name == "Notes.txt":
                        attempt = artifact_reads.count(name)
                        if attempt <= 2:
                            # The raw request arrives after the empty document was inspected.
                            target = ("Outside.txt", "Edited.txt")[attempt - 1]
                            path = "/sdcard/Download/" + target
                            if adb("shell", f"test -f {path} && printf external > {path} && cat {path}") != "external":
                                raise RuntimeError("Could not update the placeholder")
                        if attempt in (2, 3):
                            self.close_connection = True
                            return self.wfile.write(data[:3])
                    return self.wfile.write(data)
            if self.path == "/api/v1/sessions/lab-1/artifact-versions?path=Crossings.html":
                return self.reply(200, path=path, versions=[dict(version=v, size=len(data), fileFingerprint=report_hashes[v])
                                                          for v, data in report_versions.items()])
            for version, data in report_versions.items():
                if self.path != f"/api/v1/sessions/lab-1/preview/files/Crossings.html?source=artifact&raw=true&artifactVersion={version}":
                    continue
                if report_phase == "HtmlViewerTest#restoredChooserOwnership" and version == 1:
                    # Keep the original transfer in flight across the replacement shell's first request.
                    threading.Event().wait(20)
                if report_phase == "HtmlViewerTest#dismissOfflineReport":
                    # Fail the next health probe when DocumentsUI returns.
                    online.clear()
                if version == 1 and report_phase == "HtmlViewerTest#cancelVersionSwitch":
                    # Hold verification until Cancel closes the request.
                    self.connection.settimeout(10)
                    self.connection.recv(1)
                    return
                fingerprint = report_hashes[version]
                if downloads:
                    report_reads.append(version)
                    if report_reads == [2, 2]:
                        # A later save must not retarget either pending download.
                        report = b"<p>New crossing</p>"
                        report_hashes[3] = hashlib.sha256(report).hexdigest()
                        report_versions = {3: report, **report_versions}
                self.send_response(200)
                self.send_header("Content-Type", "text/html")
                self.send_header("ETag", f'"{fingerprint}"')
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                return self.wfile.write(data)
        # A delivered plan opens Results. Keep the authenticated Chat check
        # on an ordinary task while the Inbox has a separate pending delivery.
        plan = dict(task, id="lab-2", displayName="Compare trail maps")
        if variant == "debug":
            task["artifactFiles"] = inventory
            chat = dict(task, id="standalone-1", taskType="implementation", taskLifecycle="open",
                        taskGroupId="", activity=dict(state="idle"), displayName=chat_name)
            del chat["projectId"]
            general = "/api/v1/sessions?active=true&kind=worker&limit=40&compact=true&standaloneChat=true"
            if self.path == general:
                return self.reply(200, sessions=[task], nextCursor="older")
            if self.path == general + "&cursor=older":
                return self.reply(200, sessions=[chat])
            if self.path == "/api/v1/sessions/standalone-1":
                return self.reply(200, session=chat)
            # Opening More also reads task controls. A bare 404 would disable the route for this pairing.
            if self.path == "/api/v1/sessions/standalone-1/workflow":
                return self.reply(200, task=dict(taskId=chat["id"], lifecycle="open", epoch=1, revision=1))
            if self.path == "/api/v1/sessions/standalone-1/cost-limit":
                return self.reply(200, taskId=chat["id"], revision=1, reached=False, stopPending=False)
            if self.path == "/api/v1/sessions/standalone-1/task-agents":
                return self.reply(200, agents=[])
            if self.path.startswith("/api/v1/sessions/standalone-1/conversation?"):
                return self.reply(200, sessionId=chat["id"], conversationId="packing", mode="chat", latestSequence=1,
                                  controller="ready", activities=[], turns=[], messages=[
                                      dict(kind="message", id="gear", sequence=1, role="assistant", text="Bring a compass")])
        if self.path.startswith("/api/v1/inbox?"):
            pending = dict(project="lab", kind="planning", ref="report", task=plan["id"], agent=plan["id"],
                           title=plan["displayName"], created=plan["createdAt"], agentCreated=plan["createdAt"], revision=2)
            return self.reply(200, entries=[pending] if "view=attention" in self.path else [], hasMore=False)
        if self.path == "/api/v1/projects/lab/task-groups":
            return self.reply(200, groups=[dict(projectId="lab", id="park", name="Parks", revision=1)])
        if self.path == "/api/v1/sessions?active=true&kind=worker&limit=40&sort=tasks&project=lab&compact=true":
            if variant == "debug":
                return self.reply(200, sessions=[plan, task, returning])
            return self.reply(200, sessions=[plan, task], taskCounts=dict(active=2, onHold=0, completed=0))
        if self.path == "/api/v1/sessions?active=true&kind=worker&limit=40&project=lab&compact=true":
            return self.reply(200, sessions=[task, plan])
        if self.path == "/api/v1/sessions?active=true&kind=orchestrator&limit=1&project=lab":
            return self.reply(200, sessions=[])
        if self.path == "/api/v1/sessions/lab-1":
            return self.reply(200, session=task)
        if self.path == "/api/v1/sessions/lab-2":
            return self.reply(200, session=plan)
        if self.path == "/api/v1/sessions/lab-1/conversation/skills":
            return self.reply(200, skills=[])
        originals = {"/api/v1/sessions/lab-1/conversation/image?sequence=2&token=" + "a" * 64: photo}
        if downloads:
            originals["/api/v1/sessions/lab-1/conversation/attachment?sequence=2&token=" + "b" * 64] = document
            originals["/api/v1/sessions/lab-1/conversation/image?sequence=2&token=" + "c" * 64] = webp
        if self.path in originals:
            content = originals[self.path]
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(len(content)))
            self.send_header("ETag", f'"{hashlib.sha256(content).hexdigest()}"')
            self.end_headers()
            try:
                self.wfile.write(content)
            except ConnectionError:
                pass  # Ownership checks close the response after its headers.
            return
        if self.path.startswith("/api/v1/sessions/lab-1/conversation/section?"):
            cursor = parse_qs(urlsplit(self.path).query)
            if cursor == {"sequence": ["0"], "pageLimit": ["12"], "token": ["f" * 64], "offset": ["0"]}:
                return self.reply(200, token="f" * 64, offset=0, text="Survey settings", next=15)
            if cursor != {"sequence": ["1"], "token": ["e" * 64], "offset": ["0"]}:
                return self.reply(409)
            return self.reply(200, token="e" * 64, offset=0, text="First survey section", next=20)
        if self.path.startswith("/api/v1/sessions/lab-1/conversation?"):
            conversation_read.set()
            compact = "mobilePage=true" in self.path
            large = dict(kind="message", id="survey", sequence=1, revision=1, role="assistant",
                         text="Survey excerpt" if compact else "s" * 600000,
                         bodyRef=dict(token="e" * 64, format="markdown", bytes=600000, truncated=False, partial=False))
            sent = dict(kind="message", id="photo", sequence=2, revision=0, role="user", origin="human", text="Verify this map",
                        promptFiles=[dict(identity=f"attachment-{photo_key}.png", token="a" * 64, name="Map.png",
                                          mimeType="image/png", bytes=len(photo), projectId="lab", createdAt=task["createdAt"])])
            if report_phase == "HtmlViewerTest#promptDownloads":
                sent["promptFiles"].append(dict(identity=f"attachment-{webp_key}.webp", token="c" * 64, name="Map.webp",
                    mimeType="image/webp", bytes=len(webp), projectId="lab", createdAt=task["createdAt"]))
                sent["promptFiles"].append(dict(identity=f"attachment-{document_key}.bin", token="b" * 64, name="Brief.bin",
                    mimeType="application/octet-stream", bytes=len(document), projectId="lab", createdAt=task["createdAt"]))
                return self.reply(200, sessionId=task["id"], conversationId="survey", mobilePage=True, mode="chat",
                                  controller="ready", activeBranchId="survey:root", latestSequence=2,
                                  messages=[sent], turns=[], activities=[], hasMoreBefore=False)
            rows = [large, sent] if variant == "debug" and "promptFiles=true" in self.path else [large]
            return self.reply(200, sessionId=task["id"], conversationId="survey", mobilePage=compact, mode="chat", controller="ready",
                              **(dict(metadataRef=dict(pageLimit=12, token="f" * 64, format="metadata", bytes=300000,
                                                      truncated=False, partial=False)) if compact and variant == "debug" else {}),
                              activeBranchId="survey:root", latestSequence=1 if report else len(rows), compactionBranchGuard=True, capabilities=["compaction"],
                              usage=dict(contextUsed=8000 if compacted.is_set() else 32000, contextWindow=128000),
                              messages=[dict(kind="message", id="report", sequence=1, revision=1, role="assistant",
                                  text="[Saved survey](ao://sessions/lab/lab-1/artifacts/Crossings.html)" +
                                       "".join(f"\n\n[{name}](ao://sessions/lab/lab-1/artifacts/{name})" for name in artifacts))] if report else rows,
                              turns=[], activities=[], hasMoreBefore=False)
        if self.path in ("/api/v1/sessions/lab-1/task-agents", "/api/v1/sessions/lab-2/task-agents"):
            return self.reply(200, agents=[])
        if self.path != "/healthz":
            return self.reply(404)
        health_checks += 1
        check_health.wait(15)
        if report_phase == "HtmlViewerTest#dismissOfflineReport" and not online.is_set():
            return self.reply(503)
        if not online.is_set():
            # Keep adaptive setup independent of automatic network retries.
            return self.reply(403 if adaptive else 503)
        self.reply(200, status="ok", service="agent-orchestrator-daemon", pid=1)

    def do_PATCH(self):
        global chat_name
        if (self.path != "/api/v1/sessions/standalone-1" or self.headers.get("Authorization") != "Bearer " + token or
                self.headers.get("X-AO-Expected-Host-ID") != "isolated"):
            return self.reply(403)
        if json.loads(self.rfile.read(int(self.headers["Content-Length"]))) != {"displayName": "Daypack"}:
            return self.reply(400)
        chat_name = "Daypack"
        self.reply(200, ok=True, sessionId="standalone-1", displayName=chat_name)

    def do_POST(self):
        global registrations, current_revision
        if adaptive and self.path in ("/api/v1/sessions/lab-1/attachments", "/api/v1/sessions/lab-1/conversation/messages"):
            if (self.headers.get("Authorization") != "Bearer " + token or
                    self.headers.get("X-AO-Expected-Host-ID") != "isolated"):
                return self.reply(403)
            # OkHttp streams Upload without a Content-Length.
            if self.headers.get("Transfer-Encoding") == "chunked":
                data = bytearray()
                while size := int(self.rfile.readline(), 16):
                    data.extend(self.rfile.read(size))
                    self.rfile.read(2)
                self.rfile.readline()
            else:
                data = self.rfile.read(int(self.headers["Content-Length"]))
            body = json.loads(data)
            message_id = body.get("clientMessageId")
            reply_writes.append(message_id)
            prompt = "Review this screenshot"
            if self.path.endswith("/attachments"):
                image, = body["attachments"]
                if (len(reply_writes) != 1 or not message_id or body["prompt"] != prompt or
                        body["names"] != ["Screenshot_2026-12-30-22-21-32-65_fc7dae0525afffca7c529b7395a95e62.jpg"] or
                        image["mimeType"] != "image/jpeg" or not base64.b64decode(image["data"]).startswith(b"\xff\xd8\xff")):
                    return self.reply(409)
                return self.reply(201, sessionId="lab-1", paths=[reply_path], bound=True)
            expected = prompt + "\n\nAttached files (read these files in the workspace):\n- " + reply_path
            if reply_writes != [message_id, message_id] or body["text"] != expected:
                return self.reply(409)
            return self.reply(202, duplicate=False, state="running", turnId="reply")
        stop = "/api/v1/sessions/stop-agents?expectedAgentRevision=" + agent_revision
        if self.path.startswith("/api/v1/sessions/lab-3/") or self.path == stop:
            if (self.headers.get("Authorization") != "Bearer " + token or
                    self.headers.get("X-AO-Expected-Host-ID") != "isolated"):
                return self.reply(403)
            if self.path == stop and started.is_set() and closed["revision"] == 5:
                if json.loads(self.rfile.read(int(self.headers["Content-Length"]))) != dict(scope="agent", sessionId="lab-3"):
                    return self.reply(409)
                started.clear()
                closed.update(revision=6)
                return self.reply(200, agents=[dict(sessionId="lab-3", state="stopped")])
            if (self.path.endswith("/resume-agent?expectedOpenRevision=6&expectedAgentRevision=" + agent_revision)
                    and closed["revision"] == 6 and not started.is_set() and self.headers.get("Content-Length") == "0"):
                current_revision = "b" * 64
                started.set()
                restarted.set()
                return self.reply(200, ok=True, sessionId="lab-3", session=dict(id="lab-3", projectId="lab", kind="worker",
                                  mode="chat", createdAt="2026-01-01T00:00:00Z", updatedAt="2026-01-02T00:00:00Z",
                                  prs=[], agentRevision=current_revision))
            if self.path.endswith("/workflow") and closed["lifecycle"] == "completed":
                data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                if not data.pop("requestId", None) or data != dict(command="reopen", expectedRevision=4):
                    return self.reply(409)
                closed.update(lifecycle="open", revision=5, epoch=2)
                return self.reply(200, task=closed)
            if (self.path == "/api/v1/sessions/lab-3/resume-agent?expectedOpenRevision=5&expectedAgentRevision=" + completed_revision
                    and closed["epoch"] == 2 and closed["revision"] == 5
                    and self.headers.get("Content-Length") == "0" and not started.is_set()):
                current_revision = agent_revision
                started.set()
                return self.reply(200, ok=True, sessionId="lab-3")
            return self.reply(409)
        if urlsplit(self.path).path == "/api/v1/sessions/lab-1/conversation/compact":
            target = parse_qs(urlsplit(self.path).query, keep_blank_values=True)
            if target != {"expectedConversationId": ["survey"], "expectedActiveBranchId": ["survey:root"]}:
                return self.reply(409)
            if (self.headers.get("Authorization") != "Bearer " + token or
                    self.headers.get("X-AO-Expected-Host-ID") != "isolated" or
                    self.headers.get("Content-Length") != "0" or compacted.is_set()):
                return self.reply(409)
            compacted.set()
            return self.reply(202)
        registrations += 1
        body = self.rfile.read(int(self.headers["Content-Length"]))
        if (self.path != "/api/v1/remote-host/devices" or registrations != 1 or
                self.headers.get("Authorization") != "Bearer " + code or
                self.headers.get("X-AO-Expected-Host-ID") != "isolated" or
                json.loads(body).get("platform") != "android"):
            return self.reply(401)
        self.reply(200, hostId="isolated", deviceId="test", token=token, credential="pairing-code")


def pair(port, code):
    if not re.fullmatch(r"[A-Za-z0-9]{8}", code) or not port.isdecimal():
        raise RuntimeError("Unexpected fixture parameters")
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
    find("native pairing destination", lambda n: "Pair with http://" + address in n["text"])
    type_value(code)
    key("ENTER")


def secondary(emulator):
    # The test binary binds only an ephemeral loopback secondary. No local
    # daemon discovery, proxy, user profile, shared token or provider process.
    with TemporaryDirectory() as scratch, subprocess.Popen(
        [os.environ["AO_ANDROID_FIXTURE"], "-test.run=^TestAndroidSecondaryFixture$", "-test.timeout=300s" if emulator else "-test.timeout=210s"],
        env={**os.environ, "AO_ANDROID_TEST_DIR": scratch, "AO_DATA_DIR": scratch},
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
    ) as daemon:
        port = int(daemon.stdout.readline())

        def command(name, expected="ok"):
            print(name, file=daemon.stdin, flush=True)
            if daemon.stdout.readline().strip() != expected:
                raise RuntimeError("Secondary check failed at " + name)

        def api(auth, path, payload=None, expected=200, method="POST"):
            conn = HTTPConnection("127.0.0.1", port, timeout=6)
            try:
                conn.request(method if payload else "GET", "/api/v1/" + path,
                             json.dumps(payload) if payload else None, {
                                 "Authorization": "Bearer " + auth, "X-AO-Expected-Host-ID": "test-android",
                                 "Content-Type": "application/json"})
                response = conn.getresponse()
                if response.status != expected:
                    raise RuntimeError("Secondary status " + str(response.status))
                return json.loads(response.read())
            finally:
                conn.close()

        def register(name, platform):
            return api((Path(scratch) / name).read_text(), "remote-host/devices",
                       {"platform": platform, "name": platform})["token"]

        def check_automations():
            destination("Automations")
            tap(text("Survey"))
            tap(text("Setup", visible=("Overview",)))
            tap(text("Version history"))
            tap(text("Version 1"))
            control("Done", visible=("Schedule state",))
            key("BACK")
            key("BACK")
            tap(text("Activity", visible=("Overview",)))
            tap(text("Failed", visible=("All runs",)))
            text("What happened", visible=("No answer recorded", "Run details"))
            key("BACK")
            text("All runs", visible=("Failed",))
            key("BACK")
            tap(control("New automation"))
            field = lambda n: n["class"] == "android.widget.EditText"
            tap(find("automation name", field))
            type_value("Digest")
            adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "1")
            tap(find("instructions", field, index=1))
            type_value("Summarise")
            find("draft under IME", field, text="Summarise", index=1, visible=("Review",))
            tap(control("Settings"))
            tap(text("Agent & permissions"))
            tap(find("scheduled policy", lambda n: n["class"] == "android.widget.Button" and
                     has_text(n, "Approval policy") and has_text(n, "Future runs"), visible=("Account", "Model")))
            tap(find("Full access radio", lambda n: n["class"] == "android.widget.RadioButton" and
                     has_text(n, "Full access")))
            tap(control("Use full access"))
            tap(control("Done", visible=("Full access",)))
            find("draft after tick", field, text="Summarise", index=1)
            find("ready before restart", lambda n: n["class"] == "android.widget.Button" and
                 "Review" in (n["text"], n["content-desc"]) and n["enabled"] == "true")
            adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "0")
            adb("shell", "am", "start", "-W", "-S", "-n", component)
            # Cold starts deliberately land in Tasks. Return through the host drawer.
            destination("Automations", visible=("Tasks",))
            find("recovered instructions", field, text="Summarise", index=1)
            # WebView can restore focus to the prompt while the IME closes.
            settings = find("agent settings", lambda n: n["class"] == "android.widget.Button" and
                            (has_text(n, "Agent & permissions") or "Settings" in (n["text"], n["content-desc"])))
            tap(settings)
            if "Settings" in (settings["text"], settings["content-desc"]):
                tap(text("Agent & permissions"))
            control("Done", visible=("Account", "Model", "Full access"))
            key("BACK")
            find("draft after Back", field, text="Summarise", index=1)
            # A device login can change while the client is closed. The
            # recovered draft must wait for a new confirmation.
            find("blocked until login confirmed", lambda n: n["class"] == "android.widget.Button" and
                 has_text(n, "Review") and n["enabled"] == "false", visible=("Confirm login",))
            tap(find("confirm device login", lambda n: n["class"] == "android.widget.Button" and
                     has_text(n, "Confirm login") and has_text(n, "work@example.test")))
            tap(find("review automation", lambda n: n["class"] == "android.widget.Button" and
                     "Review" in (n["text"], n["content-desc"]) and n["enabled"] == "true"))
            tap(control("Create automation", visible=("Start paused", "Full access", "Summarise")))
            text("Next ·", visible=("Digest", "Active"))
            saved, = (item for item in api(desktop, "automations")["automations"] if item.get("target") == "standalone")
            assert saved["prompt"] == "Summarise" and saved["enabled"] and not saved["projectId"]
            assert saved["harness"] == "codex" and saved["approvalMode"] == "default"
            print("Android version history, run details, standalone schedule, IME, settings, recovery, Back, review and paired create passed")

        def check_updates():
            destination("Settings")
            tap(text("Daemon updates", visible=("v1.0.0 installed",)))
            tap(control("Check for updates"))
            text("Checking for updates")
            command("update-step")
            tap(control("Update now", visible=("v2.0.0",)))
            text("Unsaved work may be lost")
            key("BACK")
            tap(control("Close daemon updates", visible=("Update available",)))
            command("update-wait")
            tap(text("Manage hosts"))
            tap(text("Daemon updates", visible=("Waiting for idle",)))
            tap(text("Active work"))
            tap(control("Update now", visible=("lab-3",)))
            tap(control("Update now", visible=("Cancel", "v1.0.0", "v2.0.0", "Unsaved work may be lost")))
            text("Preparing the update")
            command("update-restart")
            tap(control("Done", visible=("Update verified", "v2.0.0")))
            text("v2.0.0 installed")
            key("BACK")
            text("v2.0.0 installed", visible=("Manage hosts",))
            print("Paired Android checked, cancelled review, escalated a wait and verified the simulated restart")

        def check_policy():
            destination("Tasks")
            tap(text("Survey creek crossings"))
            find("reply editor", lambda n: n["class"] == "android.widget.EditText")
            tap(control("More"))
            tap(text("Approval policy"))
            text("Approve for me")
            tap(find("Ask for approval radio", lambda n: n["class"] == "android.widget.RadioButton" and
                     "Ask for approval" in (n["text"] + n["content-desc"])))
            tap(find("apply policy", lambda n: n["text"] == "Apply" and n["enabled"] == "true"))
            find("reply after Apply", lambda n: n["class"] == "android.widget.EditText")
            policy = api(desktop, "sessions/lab-1/conversation/config-options?approvalPolicy=true")
            assert policy["approvalPolicy"]["approvalMode"] == "accept-edits"
            assert "shared" not in policy["approvalPolicy"]["project"]
            tap(control("More"))
            tap(text("Approval policy"))
            tap(text("Remember for this project"))
            text("Both role overrides")
            tap(control("Save"))
            text("Project policy saved")
            saved = api(desktop, "sessions/lab-1/conversation/config-options?approvalPolicy=true")["approvalPolicy"]
            assert saved["project"]["shared"] == saved["approvalMode"] == "accept-edits"
            tap(text("Remember for this project"))
            text("Forget saved policy?")
            tap(control("Forget"))
            text("Project policy cleared")
            assert "shared" not in api(desktop, "sessions/lab-1/conversation/config-options?approvalPolicy=true")["approvalPolicy"]["project"]
            print("Paired Apply, Remember and Forget committed separately")

        command("second")
        desktop = register("second", "windows")
        reverse = None
        queue = "projects/lab/work-queue"
        inbox = "inbox?view=attention&page=1"
        try:
            if emulator:
                reverse = adb("reverse", "tcp:0", "tcp:" + str(port)).strip()
                adb("shell", "am", "start", "-W", "-S", "-n", component)
                text("Pair a host")
                pair(reverse, (Path(scratch) / "pairing").read_text())
                tap(text("Lab 0"))
                if sys.argv[1:] == ["--automations"]:
                    check_automations()
                    return
                if sys.argv[1:] == ["--updates"]:
                    check_updates()
                    command("count", "2")
                    return
                if sys.argv[1:] == ["--policy"]:
                    check_policy()
                    command("count", "3")
                    return
                destination("Inbox")
                text("Needs you · 1")
                text("Workflow decision")
                background()
            else:
                phone = register("pairing", "android")
                if phone == desktop or len(api(phone, inbox)["entries"]) != 1:
                    raise RuntimeError("Independent device expected")
            command("count", "0")
            gate, = api(desktop, inbox)["entries"]
            api(desktop, "sessions/lab-1/workflow/run", dict(run=gate["run"], key=gate["ref"],
                evidence=gate["evidence"], revision=gate["revision"], requestId="desktop", choice="north"))
            command("change")
            if emulator:
                adb("shell", "am", "start", "-W", "-n", component)
                # Assert the fresh count exactly. A partial or stale count
                # ("0+" or "0?") cannot satisfy this check.
                find("fresh empty Inbox", lambda n: any("Needs you · 0 · " in label or label == "Needs you · 0"
                                                        for label in (n["text"], n["content-desc"])))
                destination("Queue")
            elif api(phone, inbox)["entries"]:
                raise RuntimeError("Stale attention")
            for count, running in enumerate((True, False), 1):
                if emulator:
                    adb("shell", "wm", "size", "reset" if running else "2260x2400")
                    action = "Start queue" if running else "Stop queue"
                    def button():
                        return find(action, lambda n: n["text"] == action and n["enabled"] == "true")
                    tap(control("More"))
                    tap(button())
                    text("Start the queue?" if running else "Stop the queue?")
                    tap(button())
                    # Wait for the refreshed queue state in the view picker.
                    text("Choose view · Work queue · " + ("Running" if running else "Stopped"))
                else:
                    revision = api(phone, queue)["queue"]["revision"]
                    if running:
                        command("lose-queue-reply")
                    try:
                        api(phone, queue, dict(running=running, revision=revision), 202, "PUT")
                    except RemoteDisconnected:
                        if not running or not api(phone, queue)["queue"]["running"]:
                            raise
                    else:
                        if running:
                            raise RuntimeError("Expected a lost queue receipt")
                if api(desktop, queue)["queue"]["running"] != running:
                    raise RuntimeError("Queue did not converge")
                command("count", str(count + 1))
            print("Authenticated two-device attention, start and stop converged with exactly three mutations")
            if emulator:
                adb("shell", "wm", "size", "reset")
                check_updates()
                command("count", "5")
                check_policy()
                command("count", "8")
            if not emulator:
                child = "sessions/lab-3"
                lead = "sessions/lab-2"
                workflow = lead + "/workflow"
                start = api(phone, workflow)["task"]
                command("deliver-plan")
                api(phone, workflow + "/implement", dict(expectedRevision=start["revision"]), 409)
                plan = api(desktop, workflow)["task"]
                assert plan["outputReady"]
                converted = api(phone, workflow + "/implement", dict(expectedRevision=plan["revision"]))["task"]
                assert api(desktop, workflow)["task"] == converted
                assert converted["epoch"] == plan["epoch"] + 1 and not converted["outputReady"]
                assert converted["planningResults"][0]["id"] == plan["planningResults"][0]["id"]
                for member in (lead, child):
                    row = api(desktop, member)["session"]
                    assert row["taskType"] == "implementation" and not row["autoReviewEnabled"]
                command("count", "5")
                root = lead + "/auto-merge"
                policy = api(phone, child + "/auto-merge")
                assert policy["taskId"] == "lab-2" and policy["revision"] == 0
                api(desktop, root, dict(enabled=True, revision=0), method="PUT")
                api(phone, root, dict(enabled=False, revision=policy["revision"]), 409, "PUT")
                current = api(phone, child + "/auto-merge")
                assert current["enabled"] and current["revision"] == 1
                api(phone, lead + "/auto-review", dict(enabled=True), method="PUT")
                assert api(desktop, lead)["session"]["autoReviewEnabled"]
                assert not api(desktop, child)["session"]["autoReviewEnabled"]
                api(desktop, lead + "/auto-review", dict(enabled=False), method="PUT")
                assert not api(phone, lead)["session"]["autoReviewEnabled"]
                assert api(phone, child + "/auto-merge") == current
                command("count", "9")
                print("Paired Android and Desktop preserved plan history and rejected a stale root policy")

                launch = "projects/phone/task-launch?worker=codex"
                config = api(phone, launch)
                assert config["defaults"]["autoReview"]
                choice, = (entry for entry in config["automation"]
                           if entry.get("autoReview") is False and not entry["autoMerge"])
                ref = "ao.implementation@1"
                preview = api(phone, "projects/phone/workflows", dict(operation="preview", definition=dict(ref=ref),
                    review=dict(worker="codex", autoReview=False), launch=dict(taskType="implementation",
                        queued=False, draft=False, autoMerge=False, fileCount=1, promptProvided=True)))
                created = api(phone, "sessions", dict(projectId="phone", clientRequestId="android-off",
                    mode="chat", kind="worker", harness="codex", taskType="implementation", prompt="Implement",
                    useMemories=False, autoMerge=False, autoReview=False, workflowRef=ref,
                    expectedLaunchKey=choice["key"], workflowReaderKey=preview["readerKey"],
                    attachments=[dict(mimeType="text/plain", data="c3VydmV5IG5vdGVz")], **{"async": True}), 201)
                task = "sessions/" + created["session"]["id"]
                saved = api(desktop, task)["session"]
                assert not saved["prs"] and not saved["autoReviewEnabled"]
                policy = api(desktop, task + "/auto-merge")
                assert policy["owner"] == "task" and not policy["enabled"] and policy["revision"] == 0
                assert config == api(phone, launch)
                command("count", "11")  # Only the workflow preview and creation.
                print("Direct Android launch stored both Off choices before a PR without any policy writes")
        finally:
            if reverse:
                adb("shell", "wm", "size", "reset")
                adb("shell", "am", "force-stop", package)
                adb("reverse", "--remove", "tcp:" + reverse)
            daemon.stdin.close()
            if daemon.wait(timeout=12):
                raise RuntimeError("Secondary fixture failed")


if sys.argv[1:] == ["--contracts"]:
    secondary(False)
    sys.exit(0)


if not re.fullmatch(r"emulator-\d+", os.getenv("ANDROID_SERIAL", "")) or adb("shell", "getprop", "ro.kernel.qemu").strip() != "1":
    raise RuntimeError("Expected an isolated emulator")

def check_media():
    from media_fixture import media
    global report, report_versions, report_hashes
    baseline = bool(os.getenv("AO_MEDIA_BASE_APK"))
    report = b"<p>Survey</p>"
    report_versions = {1: report}
    report_hashes = {1: hashlib.sha256(report).hexdigest()}
    reader = bool(os.getenv("AO_TEXT_READER"))
    if reader:
        first = "# Cover display\n\nWe tested the compact layout with a full work queue and the keyboard open.\n\n" \
            "## What changed\n\n- The list opens on active work.\n- The composer can grow while typing.\n" \
            "- Reviewer details sit below the brief.\n\n## Next checks\n\nCompare both displays.\n\n"
        notes = "### Notes\n\nLong prompts now wrap across lines so the message stays readable.\n\n"
        final = "# Unfolded display\n\nWith the phone open, we checked that the selected task and reading position survived each fold.\n\n" \
            "## What changed\n\n- The same conversation is still open.\n- Attachments keep their original order.\n" \
            "- Drafts stay with the selected task.\n\n## Final checks\n\nThe last screenshots show the keyboard open on the cover display. " \
            "No controls cover the latest reply.\n\n### Summary\n\nBoth layouts keep the composer within reach. Ready for review."
        artifacts["field-notes.md"] = (first + notes * 1310 + final).encode()
    else:
        artifacts.update(media())
    online.set()
    adb("shell", "am", "force-stop", package)
    adb("install", "-r", "app/build/outputs/apk/androidTest/fixture/app-fixture-androidTest.apk")
    result = subprocess.check_output([
        "adb", "shell", "am", "instrument", "-w", "-e", "class", "io.aoagents.android.HtmlViewerTest#" + ("largeText" if reader else "largeMedia"),
        "-e", "baseline", str(baseline).lower(), package + ".test/androidx.test.runner.AndroidJUnitRunner",
    ], text=True, timeout=220)
    if os.getenv("AO_CAPTURE"):
        output = Path(os.environ["AO_CAPTURE"])
        for name in adb("shell", "run-as", package, "ls", "cache").split():
            if re.fullmatch(r"((dark|light)-(png|pdf|zip|text)-(cover|wide)|(detail|folder)-wide)\.png|viewer-memory\.txt", name):
                (output / name).write_bytes(subprocess.check_output(
                    ["adb", "exec-out", "run-as", package, "cat", "cache/" + name], timeout=10))
        (output / "reads.json").write_text(json.dumps(artifact_reads))
    if "OK (1 test)" not in result or "FAILURES" in result:
        print(re.findall(r"HtmlViewerTest[.]kt:[0-9]+", result))
        raise RuntimeError("Media test failed")
    if reader:
        if artifact_reads != ["field-notes.md"] * 2:
            raise RuntimeError("Unexpected text transfers")
        print("Text reading, fold and Back passed", artifact_reads)
        return
    expected = [] if baseline else list(artifacts)[:3]
    if artifact_reads != expected + ["below.pdf"] + expected:
        raise RuntimeError("Unexpected artifact reads: " + str(artifact_reads))
    print("Verified downloads, page turns, region detail, archive Back and fold passed", artifact_reads)


def verify_downloads(files):
    metadata = adb("shell", "content", "query", "--uri", "content://media/external/file",
                   "--projection", "_display_name:mime_type:_size")
    for name, original in files.items():
        if name == "Notes.txt":
            name = "Field.txt"
        saved = subprocess.check_output(["adb", "exec-out", "cat", "/sdcard/Download/" + name], timeout=30)
        if saved != original:
            raise RuntimeError("Downloaded bytes differ")
        mime = {".zip": "application/zip", ".png": "image/png", ".webp": "image/webp",
                 ".txt": "text/plain", ".gif": "image/gif", ".pdf": "application/pdf", ".md": "text/markdown"}.get(
            Path(name).suffix, "application/octet-stream")
        if f"_display_name={name}, mime_type={mime}, _size={len(saved)}" not in metadata:
            raise RuntimeError("Unexpected provider metadata for " + name)
        print("Verified", name, mime, len(saved), "bytes", hashlib.sha256(saved).hexdigest())


def check_adaptive(port):
    global report, report_versions, report_hashes, report_phase
    # Keep pairing codes and server credentials out of instrumentation.
    adb("install", "-r", "app/build/outputs/apk/androidTest/fixture/app-fixture-androidTest.apk")
    if downloads:
        from media_fixture import pages
        artifacts["Design.bin"] = bytes(range(256)) * 21
        artifacts["Survey.txt"] = b"Landmark 1024\n" * 1300000
        artifacts["Notes.txt"] = b"Creek notes"
        artifacts["Checks.pdf"] = pages(65536)
        # Two frames with a loop extension and a comment.
        artifacts["River.gif"] = base64.b64decode(
            "R0lGODlhEAAQAIEAAAAA/wAAAAAAAAAAACH/C05FVFNDQVBFMi4wAwEAAAAh/gZzdXJ2ZXkAIfkEABkAAAAsAAAAABAAEAAACB0A"
            "AQgcSLCgwYMIEypcyLChw4cQI0qcSLGixYEBAQAh+QQBGQABACwAAAAAEAAQAIH/AAAAAAAAAAAAAAAIHQABCBxIsKDBgwgTKlzIsKHDhxAjSpxIsaLFgQEBADs=")
        artifacts["Review.md"] = ("# Overview\r\n\r\n" + "## Café ☕\r\n\r\n1. **Check** the map.  \r\n\r\n" * 420000 + "Final note").encode()
        report = b"<p>Survey</p>"
        report_versions = {1: report}
        online.set()
    phases = ("HtmlViewerTest#changeDownloads", "HtmlViewerTest#promptDownloads", "HtmlViewerTest#saveOriginals",
              "HtmlViewerTest#archiveDownloads", "HtmlViewerTest#reportDownloads") if downloads else (
                  "LauncherIconTest#keyCrew", "LaunchSurfaceTest#lateLightHintRecoloursVisibleError",
                  "AdaptiveTest#editAcrossFolds", "AdaptiveTest#restoreAndNavigate",
                  "AdaptiveTest#isolatedFilePreviews", "AdaptiveTest#imageGestures", "WorkdayTest#cover", "WorkdayTest#expanded",
                  "HtmlViewerTest#interactiveReport", "HtmlViewerTest#reclaimAfterRestart", "HtmlViewerTest#largeReports",
                  "HtmlViewerTest#attachedReply")
    if html_only:
        phases = ("HtmlViewerTest#reportAppearance", "HtmlViewerTest#restoreDelayedReport",
                  "HtmlViewerTest#cancelVersionSwitch", "HtmlViewerTest#splitEscape", "HtmlViewerTest#dismissOfflineReport",
                  "HtmlViewerTest#recreateDuringSave", "HtmlViewerTest#restoredChooserOwnership")
        artifacts["Survey.zip"] = b"PK"
    for phase in phases:
        report_phase = phase
        save_name = {"HtmlViewerTest#recreateDuringSave": "Recreated.html",
                     "HtmlViewerTest#restoredChooserOwnership": "Row.html"}.get(phase)
        if phase == "HtmlViewerTest#archiveDownloads":
            # Keep the original results and the ZIP journey independent.
            originals = artifacts.copy()
            artifacts.clear()
            archive = io.BytesIO()
            members = {"North/Site.txt": b"Upper crossing", "South/Site.txt": b"Lower crossing",
                       "Atlas.pdf": pages(17 * 1024 * 1024), "Index.pdf": pages(2 * 1024 * 1024, count=2001),
                       "Export.bin": bytes(range(256)), "Empty.bin": b""}
            with zipfile.ZipFile(archive, "w") as bundle:
                bundle.comment = b"Retain the complete archive"
                for name, data in members.items():
                    bundle.writestr(name, data, zipfile.ZIP_STORED if name.endswith(".pdf") else zipfile.ZIP_DEFLATED)
            artifacts["Bundle.zip"] = archive.getvalue()
        if phase == "HtmlViewerTest#reportDownloads":
            report = interactive_report(port).ljust(16 * 1024 * 1024 + 1)
            report_versions = {2: report, 1: interactive_report(port).replace(b"North bridge open", b"Earlier survey")}
        if phase == "HtmlViewerTest#largeReports":
            mib = 1024 * 1024
            sizes = [round(20.8 * mib), 50 * mib - 1, 16 * mib + 1, 16 * mib - 1, 4 * mib + 1, 4 * mib - 1]
            report_versions = {6 - i: illustrated_report(6 - i, size, artifacts["chart-2248.png"])
                               for i, size in enumerate(sizes)}
            report = report_versions[6]
        if phase == "HtmlViewerTest#interactiveReport":
            if registrations != 1 or health_checks != 1:
                raise RuntimeError("Unexpected network action on layout change")
            for name in ("chart-2248.png", "chart-3600.png"):
                artifacts[name] = (Path("../mobile/.cache") / name).read_bytes()
            archive = io.BytesIO()
            with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as bundle:
                bundle.writestr("Screens/overview.png", artifacts["chart-2248.png"])
                bundle.writestr("Review.md", "# Archive review\n\nSaved crossing notes")
                bundle.writestr("Report.html", "<script>throw 1</script>")
            artifacts["Survey.zip"] = archive.getvalue()
        if html_only or phase == "HtmlViewerTest#interactiveReport":
            report = interactive_report(port)
            saved_report = report.replace(b"North bridge open", b"Bridge checks underway").replace(
                b"'Crossings ' + samples.length + ' count '", b"'Saved count '")
            if save_name:
                saved_report = saved_report.ljust(4 * 1024 * 1024)
            if phase == "HtmlViewerTest#restoreDelayedReport":
                # The loading page scrolls a little, but not to the saved
                # offset. The full table extends the range after first paint.
                saved_report = saved_report.replace(b"110vh", b"75vh").replace(b"draw(0);", b"""
                    draw(0);
                    window.populateTable = () => setTimeout(() => {
                        document.querySelector('footer').style.marginTop = '400vh';
                        result.textContent = 'Table ready';
                    }, 1000);""")
            report_versions = {2: report, 1: saved_report}
            online.set()
        report_hashes = {v: hashlib.sha256(data).hexdigest() for v, data in report_versions.items()}
        adb("shell", "am", "force-stop", package)
        result = subprocess.check_output([
            "adb", "shell", "am", "instrument", "-w", "-e", "class",
            "io.aoagents.android." + phase,
            package + ".test/androidx.test.runner.AndroidJUnitRunner",
        ], text=True, timeout=300 if downloads else 180 if html_only else 110)
        if "OK (1 test)" not in result or "FAILURES" in result:
            # Only print test locations. Runner diagnostics can contain input values.
            for location in re.findall(r"(?:LauncherIconTest|LaunchSurfaceTest|AdaptiveTest|WorkdayTest|HtmlViewerTest|ImageDetail)[.]kt:[0-9]+", result):
                print(phase, location)
            if phase.startswith("WorkdayTest#") and os.getenv("AO_CAPTURE"):
                image = subprocess.run(["adb", "exec-out", "run-as", package, "cat", "cache/workday.png"],
                                       capture_output=True, timeout=10).stdout
                if image.startswith(b"\x89PNG\r\n\x1a\n"):
                    (Path(os.environ["AO_CAPTURE"]) / "webview-failure.png").write_bytes(image)
            raise RuntimeError("Adaptive test failed: " + phase)
        if phase == "HtmlViewerTest#archiveDownloads":
            verify_downloads({"Bundle.zip": artifacts.pop("Bundle.zip"), **{
                name.replace("/", "-"): data for name, data in members.items()}})
            artifacts.update(originals)
            if artifact_reads.count("Bundle.zip") != 1:
                raise RuntimeError(f"Expected one ZIP transfer, got {artifact_reads.count('Bundle.zip')}")
        if phase == "HtmlViewerTest#promptDownloads":
            verify_downloads({"Map.png": photo, "Map.webp": webp, "Brief.bin": document})
        if phase == "HtmlViewerTest#interactiveReport" and os.getenv("AO_CAPTURE"):
            image = subprocess.check_output(["adb", "exec-out", "run-as", package, "cat", "cache/report.png"], timeout=10)
            if not image.startswith(b"\x89PNG\r\n\x1a\n"):
                raise RuntimeError("Missing synthetic report capture")
            (Path(os.environ["AO_CAPTURE"]) / "report.png").write_bytes(image)
        if save_name:
            saved = subprocess.check_output(["adb", "exec-out", "cat", "/sdcard/Download/" + save_name], timeout=30)
            if saved != report_versions[1]:
                raise RuntimeError("Recreated save changed HTML bytes")
            print("Verified", save_name, "v1", len(saved), "bytes", hashlib.sha256(saved).hexdigest())
        print(phase, "passed")
    if html_only:
        if registrations != 1 or leak.is_set() or artifact_reads:
            raise RuntimeError("Unexpected report network access")
        return
    if downloads:
        for name, data in change_files.items():
            saved = subprocess.check_output(["adb", "exec-out", "cat", "/sdcard/Download/" + name], timeout=30)
            if saved != data:
                raise RuntimeError("Saved comparison bytes differ")
            print("Verified", name, len(saved), "bytes", hashlib.sha256(saved).hexdigest())
        if report_reads != [2, 2, 1]:
            raise RuntimeError("Report reloaded or unexpected download")
        for name, version in (("Crossings.html", 2), ("Earlier.html", 1)):
            saved = subprocess.check_output(["adb", "exec-out", "cat", "/sdcard/Download/" + name], timeout=30)
            if saved != report_versions[version]:
                raise RuntimeError("Wrong HTML version or changed bytes")
            print("Verified", name, "v" + str(version), len(saved), "bytes", hashlib.sha256(saved).hexdigest())
        if (artifact_reads.count("Survey.txt") != 1 or artifact_reads.count("Notes.txt") != 4 or leak.is_set() or
                any(artifact_reads.count(name) < 2 for name in ("Design.bin", "Checks.pdf", "River.gif", "Review.md"))):
            raise RuntimeError("Unexpected file transfers")
        if directory := os.getenv("AO_CAPTURE"):
            for capture in ("picker.png", "map-picker.png"):
                image = subprocess.check_output(["adb", "exec-out", "run-as", package, "cat", "cache/" + capture], timeout=10)
                (Path(directory) / capture).write_bytes(image)
        if "Notes.txt" in adb("shell", "ls", "/sdcard/Download"):
            raise RuntimeError("Partial output survived")
        verify_downloads(artifacts)
        return
    if len(reply_writes) != 2:
        raise RuntimeError("Expected one upload and one attached reply")
    if registrations != 1 or health_checks != 4 or leak.is_set() or artifact_reads != list(artifacts):
        raise RuntimeError("Unexpected report network access")
    print("Adaptive comparison, typing, font scale, process restart and Android Back passed")


def candidate(name):
    apk, = (Path(sys.argv[2]) / name).glob("*.apk")
    return str(apk)


def launch_candidate(name):
    subprocess.run(["adb", "install", *(["-r"] if name == "new" else []), candidate(name)], check=True, timeout=60)
    version = "1.2.3" if name == "new" else "1.2.3-rc.1"
    if "versionName=" + version not in adb("shell", "dumpsys", "package", package).split():
        raise RuntimeError("Unexpected installed candidate version")
    launch = adb("shell", "am", "start", "-W", "-S", "-n", component)
    if "Status: ok" not in launch.splitlines():
        raise RuntimeError("Candidate activity did not start")


def check_cold_pairing():
    pid = adb("shell", "pidof", "-s", package).strip()
    restored = False

    def check_process():
        if not pid or adb("shell", "pidof", "-s", package).strip() != pid:
            raise RuntimeError("Candidate process changed during cold launch")

    def recover_window():
        nonlocal restored
        check_process()
        print("Candidate window absent during cold launch, restoring foreground")
        key("KEYCODE_WAKEUP")
        adb("shell", "wm", "dismiss-keyguard")
        # Android can lose the active window again after a successful start.
        # Go through Home on a repeated loss so singleTask gets a real
        # foreground transition without force-stopping the cold process.
        if restored:
            key("HOME")
        launch = adb("shell", "am", "start", "-W", "-n", component)
        if "Status: ok" not in launch.splitlines():
            raise RuntimeError("Candidate activity did not return to foreground")
        restored = True
        check_process()

    find("Pair a host", lambda n: has_text(n, "Pair a host"), visible=("No host paired.",),
         attempts=12, interval=1, recover_window=recover_window)
    check_process()


def open_settings(version):
    destination("Settings")
    text("Agent Orchestrator")
    text("Android " + version)


def settings_padding():
    # WebView 124 can report unchecked even for selected checkboxes. The
    # full-width Settings button's left inset tracks --pad directly, without
    # including the height or rounding of intervening text.
    return bounds(text("Manage hosts"))[0]


def check_upgrade():
    destination("Tasks")
    text("Survey creek crossings")
    tap(control("Search"))
    tap(find("task search", lambda n: n["class"] == "android.widget.EditText"))
    find("focused search", lambda n: n["class"] == "android.widget.EditText" and n["focused"] == "true")
    type_value("creek")

    def check_filter(phase):
        find(phase + " project search filter",
             lambda n: n["class"] == "android.widget.EditText" and n["text"] == "creek")
        # Leave search mode with the filter applied.
        tap(control("Close search"))

    def phone_brief(restored):
        # WebView versions expose the Brief label differently. Match the
        # second editor (after Title) before checking its focus or contents.
        def brief(description, **expected):
            return find(description, lambda n: n["class"] == "android.widget.EditText", index=1, **expected)

        tap(text("New task"))
        if not restored:
            tap(brief("new task brief"))
            brief("focused task brief", focused="true")
            type_value("CheckRiver")
        field = brief("restored task brief" if restored else "unsent task brief", text="CheckRiver")
        if field["focused"] == "true":
            key("TAB")
            # WebView transfers focus asynchronously. Let it leave the input
            # before sending the single Back intended for app navigation.
            brief("task brief after Tab", focused="false", text="CheckRiver")
        key("BACK")
        text("Survey creek crossings")

    check_filter("initial")
    phone_brief(False)
    open_settings("1.2.3-rc.1")
    compact = settings_padding()
    tap(text("Compact spacing"))
    regular = settings_padding()
    if not 0 < compact < regular:
        raise RuntimeError(f"Regular spacing did not take effect ({regular=} {compact=})")
    adb("shell", "am", "force-stop", package)
    before = health_checks
    wrong = subprocess.run(["adb", "install", "-r", candidate("wrong")], timeout=45,
                           text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if not wrong.returncode or "INSTALL_FAILED_UPDATE_INCOMPATIBLE" not in wrong.stdout:
        raise RuntimeError("Expected Android to reject the foreign certificate")
    print("Android rejected the wrong signer")
    launch_candidate("new")
    tap(control("Menu"))
    text("Verified")
    text("Changed project")
    tap(control("Tasks"))
    # A true cold open after the update clears temporary task filters.
    text("Compare trail maps")
    phone_brief(True)
    text("Survey creek crossings")
    open_settings("1.2.3")
    restored = settings_padding()
    if abs(restored - regular) * 2 >= regular - compact:
        raise RuntimeError(f"Regular spacing was lost on update ({regular=} {compact=} {restored=})")
    if registrations != 1 or health_checks <= before:
        raise RuntimeError("Upgrade did not reuse the original pairing")
    print("Release upgrade retained authenticated pairing, regular spacing and unsent brief, and reset task filters")


# Exercise app Back with the AVD hardware keyboard, without an IME consuming it first.
adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "0")
if sys.argv[1:] in (["--live"], ["--policy"], ["--updates"], ["--automations"]):
    secondary(True)
    sys.exit(0)
if upgrade:
    if package in adb("shell", "pm", "list", "packages", package):
        raise RuntimeError("Cold install requires an empty AVD")
    launch_candidate("old")
    check_cold_pairing()
    print("Cold release install rendered offline React pairing")
if adaptive:
    adb("install", "-r", os.environ.get("AO_MEDIA_BASE_APK", "app/build/outputs/apk/fixture/app-fixture.apk") if media_only else "app/build/outputs/apk/fixture/app-fixture.apk")
    adb("shell", "am", "start", "-W", "-S", "-n", component)

with ThreadingHTTPServer(("127.0.0.1", 0), Listener) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = adb("reverse", "tcp:0", "tcp:" + str(server.server_port)).strip()
    try:
        pair(port, code)
        text("Pairing saved")
        if media_only:
            check_media()
            sys.exit(0)
        if adaptive:
            check_adaptive(port)
            sys.exit(0)
        adb("shell", "am", "force-stop", package)
        online.set()
        adb("shell", "am", "start", "-W", "-n", component)
        menu = control("Menu", visible=("Choose view · Tasks",))
        if "mInputShown=true" in adb("shell", "dumpsys", "input_method"):
            raise RuntimeError("Keyboard opened on cold launch")
        tap(menu)
        text("First project", visible=("Verified",))
        ready.set()
        text("Changed project")
        key("BACK")
        if registrations != 1 or health_checks < 2:
            raise RuntimeError("Unexpected registration or health check count")
        print("Independent pairing survived failed health and cold restart")
        destination("Inbox", visible=("Survey creek crossings",))
        if upgrade:
            text("Needs you · 1")
            check_upgrade()
            sys.exit(0)
        destination("Tasks", visible=("Needs you · 1", "Review Planning result"))
        destination("General Chat", visible=("Compare trail maps", "Review Planning result"))
        tap(text("Packing checklist"))
        tap(control("More", visible=("Bring a compass",)))
        tap(control("Rename chat"))
        find("selected name", lambda n: n["class"] == "android.widget.EditText" and
             "Packing checklist" in n["text"], focused="true")
        type_value("Daypack")
        tap(control("Save", visible=("7 / 100",)))
        text("Daypack", visible=("Bring a compass",))
        key("BACK")
        text("Daypack", visible=("General Chat",))
        print("WebView standalone rename preserved history and refreshed the chat list")
        key("BACK")
        completed = text("Check walking times", visible=("Survey creek crossings",))
        print("WebView Tasks and General Chat read full legacy rows with", len(json.dumps(inventory).encode()), "bytes of files")
        tap(completed)
        tap(control("More", visible=("Timing recorded",)))
        tap(control("Resume task"))
        text("Reopen this completed task")
        key("BACK")
        if closed["lifecycle"] != "completed":
            raise RuntimeError("Back reopened the task")
        tap(control("More"))
        tap(control("Resume task"))
        tap(find("confirmed resume", lambda n: n["class"] == "android.widget.Button" and
                 "Resume task" in (n["text"], n["content-desc"]), enabled="true"))
        if not started.wait(10):
            raise RuntimeError("Missing guarded resume")
        find("resumed chat", lambda n: n["class"] == "android.widget.EditText", enabled="true")
        tap(control("More"))
        tap(control("Restart agent"))
        text("Current work may be interrupted")
        key("BACK")
        if closed["revision"] != 5:
            raise RuntimeError("Back dispatched a stop")
        tap(control("More"))
        tap(control("Restart agent"))
        tap(control("Restart agent"))
        if not restarted.wait(10):
            raise RuntimeError("Missing guarded restart")
        text("Agent restarted", visible=("Timing recorded",))
        key("BACK")
        print("WebView completed history, cancellation, reopen, guarded resume and restart passed")
        # The IME observes this setting asynchronously. Enable it before
        # entering Chat so the first composer tap cannot race the change.
        adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "1")
        tap(text("Survey creek crossings"))
        if not conversation_read.wait(10):
            raise RuntimeError("Missing authenticated conversation read")

        def field(n):
            return n["class"] == "android.widget.EditText"

        def closed_composer(stage):
            editor = find("unfocused chat " + stage, field, focused="false")
            if "mInputShown=true" in adb("shell", "dumpsys", "input_method"):
                raise RuntimeError("Chat keyboard opened " + stage)
            return editor

        closed_composer("on entry")
        tap(control("Open Map.png · 1 of 1"))
        tap(control("Expand image"))
        control("Exit full screen")
        key("BACK")
        control("Expand image")
        key("BACK")
        control("Open Map.png · 1 of 1", visible=("Verify this map",))
        print("WebView conversation image, expansion and two Android Back presses passed")
        tap(control("Read full reply"))
        control("Load more", visible=("First survey section",))
        key("BACK")
        control("Read full reply")
        tap(control("More"))
        tap(control("Conversation details"))
        control("Load more", visible=("Survey settings",))
        key("BACK")
        control("Read full reply")
        print("WebView large reply, snapshot details and Android Back passed")
        if control("Send message")["enabled"] != "false":
            raise RuntimeError("Empty message can be sent")
        initial = closed_composer("after reader Back")
        tap(initial)
        # WebView focus and the first inset-adjusted layout arrive separately.
        focused = find("focused chat composer", field, focused="true")
        if bounds(focused)[3] >= bounds(initial)[1]:
            find("typing above keyboard", lambda n: field(n) and bounds(n)[3] < bounds(initial)[1], focused="true")
        if "mInputShown=true" not in adb("shell", "dumpsys", "input_method"):
            raise RuntimeError("Chat keyboard did not open")
        type_value("/co")

        def capture_command(state):
            if directory := os.getenv("AO_CAPTURE"):
                image = subprocess.check_output(["adb", "exec-out", "screencap", "-p"], timeout=10)
                (Path(directory) / ("webview-" + state + ".png")).write_bytes(image)

        suggestion = text("Summarise the conversation")
        capture_command("picker")
        tap(suggestion)
        find("filled command", field, text="/compact")
        if compacted.is_set():
            raise RuntimeError("Picking a command dispatched it")
        capture_command("filled")
        # WebView may still report the pre-IME bounds of the send arrow.
        key("BACK")
        find("retained command", lambda n: field(n) and bounds(n)[3] >= bounds(initial)[1], text="/compact")
        # Hold the real authenticated probe across a warm return. A failed
        # probe must keep the draft without dispatching the pending command.
        background()
        check_health.clear()
        online.clear()
        adb("shell", "am", "start", "-W", "-n", component)
        find("draft during probe", field, text="/compact", visible=("Reconnecting · Drafts only",))
        check_health.set()
        find("draft while offline", field, text="/compact", visible=("Offline · Drafts only",))
        retry = find("offline retry", lambda n: n["class"] == "android.widget.Button" and
                     "Reconnect" in (n["text"], n["content-desc"]) and n["enabled"] == "true")
        online.set()
        tap(retry)
        find("draft on return", field, text="/compact")
        if compacted.is_set():
            raise RuntimeError("Reconnect dispatched the draft")
        print("WebView delayed return, offline draft and reconnect passed")
        send = find("compaction after reconnect", lambda n: n["class"] == "android.widget.Button" and
                    "Compact conversation" in (n["text"], n["content-desc"]) and n["enabled"] == "true")
        tap(send)
        if not compacted.wait(10):
            raise RuntimeError("Missing authenticated bodyless compact")
        find("accepted command", lambda n: field(n) and n["text"] != "/compact", visible=("8,000 of 128,000",))
        capture_command("accepted")
        tap(text("Choose view · Survey creek crossings · Chat"))
        # WebView can expose aria-pressed choices as toggle buttons.
        tap(find("Details", lambda n: "Details" in (n["text"], n["content-desc"])))
        tap(text("Technical details"))
        text("Interface")
        key("BACK")
        closed_composer("after Details Back")
        adb("shell", "settings", "put", "secure", "show_ime_with_hard_keyboard", "0")
        print("WebView chat entry, IME, slash selection and bodyless compaction passed")
        key("BACK")
        tap(text("Choose view · Tasks"))
        text("Archived")
        key("BACK")
        key("BACK")
        control("Manage hosts")
        background()
        identity_changed.set()
        adb("shell", "am", "start", "-W", "-n", component)
        text("Host identity couldn’t be verified")
        if "Changed project" in adb("exec-out", "uiautomator", "dump", "/dev/tty"):
            raise RuntimeError("Cached project visible after identity change")
        identity_changed.clear()
        tap(control("Reconnect"))
        tap(control("Manage hosts"))
        tap(text("Pair another host"))
        text("Pair a host")
        key("BACK")
        tap(find("Host settings label", lambda n: "Settings for fixture" in (n["text"] + n["content-desc"]),
                 visible=("Pair another host",)))
        tap(find("paired name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixture"))
        find("focused name", lambda n: n["class"] == "android.widget.EditText" and n["focused"] == "true")
        key("MOVE_END")
        type_value("edit")
        find("edited name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixtureedit")
        adb("shell", "am", "start", "-W", "-S", "-n", component)
        find("recovered name", lambda n: n["class"] == "android.widget.EditText" and n["text"] == "fixtureedit",
             visible=("Verified",))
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
