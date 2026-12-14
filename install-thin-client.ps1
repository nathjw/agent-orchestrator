#Requires -Version 7.4
# Build Agent Orchestrator in this checkout without installing or starting a local daemon.
# Windows counterpart of install-thin-client.sh.
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true # A failing native command stops the script, like `set -e`.

$usage = @'
Usage: .\install-thin-client.ps1
Installs pinned dependencies, checks, builds, and audits Agent Orchestrator.
Bootstraps a verified Node 24 under ~/.ao/thin-client/build-tools if needed.
Set AO_THIN_DATA_DIR to use a different absolute thin-client state directory.
'@
if ($args.Count) {
	if ($args[0] -in '-h', '--help') { $usage; exit 0 }
	[Console]::Error.WriteLine($usage); exit 2
}
if (-not $IsWindows) { [Console]::Error.WriteLine('Use ./install-thin-client.sh on Linux and macOS.'); exit 1 }

$repoRoot = $PSScriptRoot
$thinDataDir = $env:AO_THIN_DATA_DIR ? $env:AO_THIN_DATA_DIR : (Join-Path $HOME '.ao\thin-client')
if (-not [IO.Path]::IsPathFullyQualified($thinDataDir)) { [Console]::Error.WriteLine('AO_THIN_DATA_DIR must be an absolute path.'); exit 2 }
$toolsDir = Join-Path $thinDataDir 'build-tools'
$nodeVersion = '24.22.3'
$arch = switch ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
	X64 { 'x64' }
	Arm64 { 'arm64' }
	default { [Console]::Error.WriteLine('Unsupported CPU architecture.'); exit 1 }
}

# Scripts share the caller's process environment; restore what this one changes.
$envNames = 'PATH', 'npm_config_cache', 'electron_config_cache', 'npm_config_os', 'npm_config_cpu'
$savedEnv = @{}
foreach ($name in $envNames) { $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name) }
$nodeStage = $null
try {
	$hasNode = (Get-Command node -CommandType Application -ErrorAction Ignore) -and (Get-Command npm.cmd -CommandType Application -ErrorAction Ignore)
	if (-not $hasNode -or (node --version) -notmatch '^v24\.') {
		$nodeName = "node-v$nodeVersion-win-$arch"
		$nodeDir = Join-Path $toolsDir $nodeName
		if (-not (Test-Path -LiteralPath "$nodeDir\node.exe") -or -not (Test-Path -LiteralPath "$nodeDir\npm.cmd")) {
			if (Test-Path -LiteralPath $nodeDir) { throw "Incomplete Node installation at $nodeDir; move it aside and retry." }
			$nodeStage = New-Item -ItemType Directory -Force -Path (Join-Path $toolsDir ".node-install.$([Guid]::NewGuid().ToString('N').Substring(0, 6))")
			$archive = "$nodeName.zip"
			$baseUrl = "https://nodejs.org/dist/v$nodeVersion"
			"Installing Node $nodeVersion under $toolsDir"
			Invoke-WebRequest -Uri "$baseUrl/SHASUMS256.txt" -OutFile "$nodeStage\SHASUMS256.txt"
			Invoke-WebRequest -Uri "$baseUrl/$archive" -OutFile "$nodeStage\$archive"
			$expected = Get-Content -LiteralPath "$nodeStage\SHASUMS256.txt" |
				ForEach-Object { $fields = -split $_; if ($fields.Count -ge 2 -and $fields[1] -eq $archive) { $fields[0] } } |
				Select-Object -First 1
			$actual = (Get-FileHash -Algorithm SHA256 -LiteralPath "$nodeStage\$archive").Hash
			if ($expected -notmatch '^[0-9A-Fa-f]{64}$' -or $actual -ne $expected) {
				throw 'Node download checksum verification failed; nothing was installed.'
			}
			[IO.Compression.ZipFile]::ExtractToDirectory("$nodeStage\$archive", $nodeStage)
			Move-Item -LiteralPath "$nodeStage\$nodeName" -Destination $nodeDir
		}
		$env:PATH = "$nodeDir;$env:PATH"
	}

	if (-not (Get-Command git -ErrorAction Ignore)) { throw 'Git is required to install the locked frontend dependencies.' }
	$env:npm_config_cache ??= Join-Path $toolsDir 'npm-cache'
	$env:electron_config_cache ??= Join-Path $toolsDir 'electron-cache'
	# The app is built for this host; ignore an os/cpu override from a user .npmrc,
	# which would otherwise install another platform's native build tools.
	$env:npm_config_os = 'win32'
	$env:npm_config_cpu = $arch
	"Using Node $(node --version) and npm $(npm.cmd --version)"

	# The thin build has no native execution dependencies. Skip dependency lifecycle
	# scripts, including excluded SQLite/agent tooling; Forge downloads Electron.
	# Both packages are workspaces locked by the root package-lock.json.
	npm.cmd --prefix $repoRoot ci --ignore-scripts --no-audit --no-fund
	foreach ($script in 'thin:test', 'typecheck', 'thin:package', 'thin:audit') {
		npm.cmd --prefix "$repoRoot\frontend" run $script
	}
	"`nAgent Orchestrator is ready. Run:`n  $repoRoot\run-thin-client.ps1"
} catch {
	[Console]::Error.WriteLine($_.Exception.Message)
	exit 1
} finally {
	if ($nodeStage) { Remove-Item -LiteralPath $nodeStage -Recurse -Force -ErrorAction Ignore }
	foreach ($name in $envNames) { [Environment]::SetEnvironmentVariable($name, $savedEnv[$name]) }
}
