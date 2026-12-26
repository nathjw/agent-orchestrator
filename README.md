# Agent Orchestrator

Run AI coding agents like Claude Code and Codex side by side from one desktop app. Work on your own computer or connect to another machine over SSH.

- **Work in parallel.** Ask one agent to fix a bug while another plans a feature. Each task has its own copy of the project files.
- **Track progress.** One board shows active tasks, questions from agents and pull requests ready for review.
- **Guide the work.** Reply in chat, open a terminal or [queue tasks](docs/workflows.md#queue-work). You can also [automate reviews and merges](docs/workflows.md#review-and-merge).

[Install on Windows, macOS or Linux](#1-install-the-desktop-app) · [Install and pair Android](docs/android-release.md) · [Supported agents](docs/harnesses.md) · [Updates](docs/release-install.md)

![Project board showing active tasks, agents waiting for input and pull requests ready for review or merge](docs/images/project-board.png)

## 1. Install the desktop app

You’ll need Git and access to [a supported coding agent](docs/harnesses.md). You can install the agent and sign in from the app later.

The desktop app shows your projects. A background service runs your agents. It’s easiest to install both on one computer.

Paste the whole block for your system as one command in PowerShell or Terminal.
It checks the installer against GitHub’s latest immutable release before running it.

<details>
<summary><strong>Windows x64</strong> · PowerShell 7.4+</summary>

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $api = 'https://api.github.com/repos/nathjw/agent-orchestrator/releases'
    $r = Invoke-RestMethod "$api/latest"
    $a = @($r.assets | Where-Object { $_.name -ceq 'install-client.ps1' -and $_.state -ceq 'uploaded' })
    if (!$true.Equals($r.immutable) -or $a.Count -ne 1) { throw 'Expected an immutable GitHub release' }
    $file = New-TemporaryFile
    try {
        Invoke-WebRequest "$api/assets/$([long]$a[0].id)" -Headers @{Accept='application/octet-stream'} -OutFile $file.FullName
        if ("sha256:$((Get-FileHash $file.FullName).Hash)" -ne $a[0].digest) { throw 'Installer digest mismatch' }
        & ([scriptblock]::Create([IO.File]::ReadAllText($file.FullName))) public
    } finally { $file.Delete() }
}
```

</details>

<details>
<summary><strong>macOS (Apple Silicon) or Linux x64</strong> · Bash, curl, Python 3.12+</summary>

```bash
python3 -I -c '
import hashlib, json, os, subprocess, sys
def get(path, accept):
    return subprocess.check_output(["curl", "-q", "-fsSL", "--proto", "=https", "-H", "Accept: "+accept, "https://api.github.com/repos/nathjw/agent-orchestrator/releases/"+path])
r = json.loads(get("latest", "application/vnd.github+json"))
if r.get("immutable") is not True: sys.exit("Expected an immutable GitHub release")
a, = [a for a in r["assets"] if a["name"] == "install-client.sh" and a["state"] == "uploaded"]
script = get("assets/"+str(int(a["id"])), "application/octet-stream")
if a["digest"] != "sha256:"+hashlib.sha256(script).hexdigest(): sys.exit("Installer digest mismatch")
os.execl("/bin/bash", "bash", "-c", script, "--", *sys.argv[1:])
' public
```

</details>

## 2. Install the background service

Run this step on the computer with your code, called the **host**. Agents can work with the app closed while the host is awake and the service is running.

Run both commands as your regular user. Agents inherit your permissions. The first command starts the service (daemon). The second prints an **address** and a **pairing code**.

<details>
<summary><strong>Windows x64</strong> · PowerShell 7+ and Git for Windows</summary>

Install [Git for Windows](https://gitforwindows.org/) and check that `git --version` works in PowerShell.

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $api = 'https://api.github.com/repos/nathjw/agent-orchestrator/releases'
    $r = Invoke-RestMethod "$api/latest"
    $a = @($r.assets | Where-Object { $_.name -ceq 'install-daemon.ps1' -and $_.state -ceq 'uploaded' })
    if (!$true.Equals($r.immutable) -or $a.Count -ne 1) { throw 'Expected an immutable GitHub release' }
    $file = New-TemporaryFile
    try {
        Invoke-WebRequest "$api/assets/$([long]$a[0].id)" -Headers @{Accept='application/octet-stream'} -OutFile $file.FullName
        if ("sha256:$((Get-FileHash $file.FullName).Hash)" -ne $a[0].digest) { throw 'Installer digest mismatch' }
        & ([scriptblock]::Create([IO.File]::ReadAllText($file.FullName))) public
    } finally { $file.Delete() }
}
```

```powershell
& "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only
```

</details>

<details>
<summary><strong>macOS or Linux</strong> · Git, Bash, curl, Python 3.12+</summary>

- [macOS](docs/macos-daemon.md) (Apple Silicon) requires a logged-in desktop session.
- [Linux](docs/operations.md) (x64 or ARM64) requires glibc 2.36+ and a systemd user session.

```bash
python3 -I -c '
import hashlib, json, os, subprocess, sys
def get(path, accept):
    return subprocess.check_output(["curl", "-q", "-fsSL", "--proto", "=https", "-H", "Accept: "+accept, "https://api.github.com/repos/nathjw/agent-orchestrator/releases/"+path])
r = json.loads(get("latest", "application/vnd.github+json"))
if r.get("immutable") is not True: sys.exit("Expected an immutable GitHub release")
a, = [a for a in r["assets"] if a["name"] == "install-daemon.sh" and a["state"] == "uploaded"]
script = get("assets/"+str(int(a["id"])), "application/octet-stream")
if a["digest"] != "sha256:"+hashlib.sha256(script).hexdigest(): sys.exit("Installer digest mismatch")
os.execl("/bin/bash", "bash", "-c", script, "--", *sys.argv[1:])
' --public
```

```sh
~/.ao/local-host/ao remote-host enable --loopback-only
```

</details>

<details>
<summary>Already using Agent Sandbox?</summary>

If your sandbox uses private releases, sign in to GitHub CLI in the virtual machine first.

In Agent Sandbox Desktop, choose **Launch harness** → **Launch** beside **orchestrator**. Select **Install Agent Orchestrator Desktop** if prompted, then **Open in Agent Orchestrator Desktop**. Keep the tunnel open and skip to [your first task](#start-your-first-task).

From the command line, run `asb harness orchestrator` on the host and pair manually.

</details>

## 3. Pair and start a task

If you installed both parts on one computer, use the address from step 2.

<details>
<summary>Using two computers? Connect over SSH first.</summary>

You’ll need SSH access to the host ([OpenSSH Server on Windows](docs/windows-daemon.md#connect)). Run this on the computer with the desktop app. Replace `user@host` with your SSH login and the **last** `3011` with the port from step 2.

```sh
ssh -N -L 3011:127.0.0.1:3011 user@host
```

Keep this terminal open. Use `http://127.0.0.1:3011` in the app.

</details>

1. Open **Agent Orchestrator** and select **Add remote host**, even for your own computer.
2. Give the host a name, enter the address and pairing code, then select **Add host**.

The code expires in ten minutes. For a new code, replace `enable --loopback-only` with `pair` in the last command from step 2.

### Start your first task

1. Next to the host name, open **⋮ → Host settings → Harnesses**. Check **Show all harnesses** to see available agents. Choose one, then install it and sign in under **Account**.
2. Select **Add project → Open a local folder** and choose a Git repository on the host, or use **Clone a repo** to download one.
3. Select the agent you just set up for **Worker agent** and **Orchestrator agent**, then select **Create and start**.
4. On the project board, select **+ Task**. To ask a question, set **Task type** to **Planning**. Try this prompt and select **↑** to send it.

> How do I run the tests in this project? List the commands without changing any files.

![New task with Planning selected and a question about running the project’s tests](docs/images/first-task.png)

Ask follow-up questions in chat. To change code, choose **Implementation** for your next task.

[Review and merge changes](docs/workflows.md#review-and-merge) · [Track spending](docs/workflows.md#limit-spending) · [More installation options](docs/release-install.md)

---

[Development](docs/development.md) · [Issues](https://github.com/nathjw/agent-orchestrator/issues/new/choose) (public PRs closed) · [Report a security issue privately](SECURITY.md)

Agent Orchestrator is an independent fork of [Orchestrator.inc](https://github.com/OrchestratorInc/agent-orchestrator) with no affiliation to the original project. If you use both apps, keep their data separate. Thanks to the original team and contributors. [Acknowledgements](ACKNOWLEDGEMENTS.md) · [Apache 2.0](LICENSE)
