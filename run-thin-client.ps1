#Requires -Version 7.4
# Launch only the packaged thin client; no Node, build step, or local daemon.
# Windows counterpart of run-thin-client.sh.
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'

if ($args.Count -and $args[0] -in '-h', '--help') {
	@'
Usage: .\run-thin-client.ps1 [Electron arguments]
Runs the packaged Agent Orchestrator built by .\install-thin-client.ps1.
State defaults to ~/.ao/thin-client; override with AO_THIN_DATA_DIR.
'@
	exit 0
}
if (-not $IsWindows) { [Console]::Error.WriteLine('Use ./run-thin-client.sh on Linux and macOS.'); exit 1 }

$repoRoot = $PSScriptRoot
$arch = switch ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
	X64 { 'x64' }
	Arm64 { 'arm64' }
	default { [Console]::Error.WriteLine('Unsupported CPU architecture.'); exit 1 }
}
$executable = "$repoRoot\frontend\out\ao-remote-win32-$arch\ao-remote.exe"
if (-not (Test-Path -LiteralPath $executable -PathType Leaf)) {
	[Console]::Error.WriteLine("Agent Orchestrator has not been built for win32/$arch. Run:`n  $repoRoot\install-thin-client.ps1")
	exit 1
}

# AO_DATA_DIR can be inherited from the full upstream app. Require the dedicated
# override here so starting this client cannot accidentally reuse that app's data.
$dataDir = $env:AO_THIN_DATA_DIR ? $env:AO_THIN_DATA_DIR : (Join-Path $HOME '.ao\thin-client')
if (-not [IO.Path]::IsPathFullyQualified($dataDir)) { [Console]::Error.WriteLine('AO_THIN_DATA_DIR must be an absolute path.'); exit 2 }

# Scripts share the caller's process environment; restore it after the app exits.
$envNames = 'AO_DATA_DIR', 'ELECTRON_RUN_AS_NODE', 'CHROME_DEVEL_SANDBOX'
$savedEnv = @{}
foreach ($name in $envNames) { $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name) }
try {
	$env:AO_DATA_DIR = $dataDir
	$env:ELECTRON_RUN_AS_NODE = $null
	$env:CHROME_DEVEL_SANDBOX = $null
	# Piping makes PowerShell wait for this GUI-subsystem executable and keep its exit code.
	& $executable @args | Out-Host
	$exitCode = $LASTEXITCODE
} finally {
	foreach ($name in $envNames) { [Environment]::SetEnvironmentVariable($name, $savedEnv[$name]) }
}
exit $exitCode
