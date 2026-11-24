#Requires -Version 7.4
# Build all host components in Docker, then install with ASB. Pass a sandbox name.
$ErrorActionPreference = 'Stop'
# `python3` on Windows is often the Microsoft Store stub; prefer the py launcher.
$python = (Get-Command py -CommandType Application -ErrorAction Ignore) ? @('py', '-3') : @('python')
& $python[0] @($python | Select-Object -Skip 1) "$PSScriptRoot\scripts\asb-daemon.py" deploy @args
exit $LASTEXITCODE
