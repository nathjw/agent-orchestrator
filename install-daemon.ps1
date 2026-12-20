# Self-contained bootstrap for Windows x64. Run with PowerShell 7 or later.
[CmdletBinding(DefaultParameterSetName='Release')]
param(
    [Parameter(ParameterSetName='Release', Position=0)]
    [ValidateSet('public','gh')][string]$Access = 'public',
    [Parameter(ParameterSetName='Release')][Alias('Tag')][string]$Version,
    [Parameter(ParameterSetName='Bundle', Mandatory)][string]$Bundle,
    [switch]$Update,
    [switch]$Foreground
)

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    # Handle native exit codes explicitly while polling for readiness.
    $PSNativeCommandUseErrorActionPreference = $false
    Set-StrictMode -Version 3
    if ($PSVersionTable.PSVersion.Major -lt 7 -or !$IsWindows -or
        [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
        throw 'Run this installer in PowerShell 7+ on Windows x64.'
    }
    if ($Foreground -and $Update) { throw 'Updates preserve the original startup mode.' }
    if (!(Get-Command git.exe -CommandType Application -ErrorAction SilentlyContinue)) {
        throw 'Install Git for Windows and add it to PATH.'
    }
    $tar = Join-Path ([Environment]::SystemDirectory) 'tar.exe'
    if (![IO.File]::Exists($tar)) { throw 'This installer requires the Windows tar.exe utility.' }
    $publisher = 'nathjw/agent-orchestrator'
    $target = 'daemon-windows-x64'
    $feedName = 'ao-daemon-windows.json'
    $number = '(?:0|[1-9][0-9]*)'
    $identifier = "(?:$number|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
    $tagPattern = "\Av$number\.$number\.$number(?:-$identifier(?:\.$identifier)*)?\z"
    if ($Version -and $Version -cnotmatch $tagPattern) { throw 'Expected a release tag such as v1.2.3.' }
    $parent = Join-Path $HOME '.ao'
    $root = Join-Path $parent 'local-host'
    $current = Join-Path $root 'current'
    $cli = Join-Path $root 'ao.cmd'
    $runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    $loginName = 'AgentOrchestratorDaemon'
    $login = '"{0}\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -WindowStyle Hidden -Command "& (Join-Path $HOME ''.ao\local-host\ao.cmd'') daemon"' -f $env:SystemRoot
    $launcher = @'
@echo off
setlocal DisableDelayedExpansion
set "AO_DATA_DIR=%~dp0data"
set "AO_RUN_FILE=%~dp0running.json"
set "AO_ACP_RUNTIME_DIR=%~dp0current\resources\acp-runtime"
set "AO_DAEMON_UPDATE_MODE=pinned"
"%~dp0current\resources\daemon\ao.exe" %*
'@
    $launcher = ($launcher -replace '\r?\n', "`r`n") + "`r`n"

    function Read-JsonFile($Path) {
        ConvertFrom-Json -InputObject ([IO.File]::ReadAllText($Path)) -AsHashtable -NoEnumerate
    }

    function Save-GitHubFile($Endpoint, $File, $Type = 'application/octet-stream') {
        $path = "repos/$publisher/releases$Endpoint"
        if ($Access -eq 'public') {
            Invoke-WebRequest -Uri "https://api.github.com/$path" -Headers @{Accept=$Type} -OutFile $File
            return
        }
        # Native output redirection through older PowerShell versions corrupts binary downloads.
        $start = [Diagnostics.ProcessStartInfo]::new((Get-Command gh.exe -CommandType Application).Source)
        $start.UseShellExecute = $false
        $start.RedirectStandardOutput = $true
        foreach ($arg in 'api','--hostname','github.com',$path,'-H',"Accept: $Type") { $start.ArgumentList.Add($arg) }
        $stream = [IO.File]::Create($File)
        try {
            $process = [Diagnostics.Process]::Start($start)
            try {
                $process.StandardOutput.BaseStream.CopyTo($stream)
                $process.WaitForExit()
                if ($process.ExitCode) { throw 'GitHub download failed. Check gh auth status and repository access.' }
            } finally { $process.Dispose() }
        } finally { $stream.Dispose() }
    }

    function Get-Pages($Endpoint) {
        $file = Join-Path $scratch 'page.json'
        $page = 1
        do {
            Save-GitHubFile "$($Endpoint)?per_page=100&page=$page" $file 'application/vnd.github+json'
            $rows = Read-JsonFile $file
            if ($rows -isnot [array]) { throw 'Invalid GitHub page.' }
            foreach ($row in $rows) {
                if ($row.id -isnot [long] -or $row.id -le 0) { throw 'Invalid GitHub ID.' }
                $row
            }
            $page++
        } while ($rows.Count -eq 100)
    }

    function Save-Asset($Assets, $Name) {
        if (!$Assets.ContainsKey($Name)) { throw "Missing release asset $Name" }
        Save-GitHubFile "/assets/$($Assets[$Name])" (Join-Path $scratch $Name)
    }

    function Assert-Build($Info, $Tag) {
        if ($Info.formatVersion -isnot [long] -or $Info.formatVersion -ne 1 -or
            $Tag -isnot [string] -or $Tag -cnotmatch $tagPattern -or !$Tag.Equals($Info.tag) -or
            !$Tag.Substring(1).Equals($Info.version) -or
            $Info.sourceCommit -isnot [string] -or $Info.sourceCommit -cnotmatch '\A[0-9a-f]{40}\z' -or
            $Info.schemaCompatibility -isnot [string] -or $Info.schemaCompatibility -cnotmatch '\Aao-sqlite-[0-9a-f]{40}\z') {
            throw 'Invalid daemon release identity.'
        }
    }

    function Find-Release {
        $releases = @{}
        foreach ($row in Get-Pages '') {
            $tag = $row.tag_name
            if ($row.draft -isnot [bool] -or $row.draft -or $tag -isnot [string] -or $tag -cnotmatch $tagPattern) { continue }
            if ($Version) {
                if ($tag -cne $Version) { continue }
            } elseif ($tag.Contains('-') -or $row.prerelease) { continue }
            if ($row.prerelease -isnot [bool] -or $row.prerelease -ne $tag.Contains('-') -or $releases.ContainsKey($tag)) {
                throw 'Ambiguous or inconsistent release channel.'
            }
            $releases[$tag] = $row.id
        }
        foreach ($tag in ($releases.Keys | Sort-Object { [semver]$_.Substring(1) } -Descending)) {
            $assets = [hashtable]::new([StringComparer]::Ordinal)
            foreach ($row in Get-Pages "/$($releases[$tag])/assets") {
                if ($row.name -cnotlike 'ao-daemon-*-windows-x64.*' -and $row.name -cne $feedName) { continue }
                if ($assets.ContainsKey($row.name) -or $row.state -cne 'uploaded') { throw 'Invalid GitHub asset.' }
                $assets[$row.name] = $row.id
            }
            if (!$assets.ContainsKey($feedName)) { continue }
            Save-Asset $assets $feedName
            $feed = Read-JsonFile "$scratch\$feedName"
            Assert-Build $feed $tag
            $api = $feed.apiCompatibility
            $channel = if ($tag.Contains('-')) { 'prerelease' } else { 'stable' }
            if (!$publisher.Equals($feed.publisher) -or !'daemon-windows'.Equals($feed.component) -or
                !$channel.Equals($feed.channel) -or $feed.releaseNotes -isnot [string] -or !$feed.releaseNotes.Trim() -or
                $api.min -isnot [long] -or $api.max -isnot [long] -or $api.min -lt 1 -or $api.max -lt $api.min) {
                throw 'Invalid Windows daemon feed.'
            }
            if ($api.min -gt 1) { continue }
            $stem = "ao-daemon-$tag-windows-x64"
            if ($feed.targets -isnot [array] -or $feed.targets.Count -ne 1 -or
                !$target.Equals($feed.targets[0].target) -or !"$stem.tar.gz".Equals($feed.targets[0].archive)) {
                throw 'Unexpected Windows daemon target.'
            }
            Save-Asset $assets "$stem.manifest.json"
            $manifest = Read-JsonFile "$scratch\$stem.manifest.json"
            foreach ($field in 'formatVersion','tag','version','sourceCommit','schemaCompatibility') {
                if (!$feed[$field].Equals($manifest[$field])) { throw 'Daemon manifest identity mismatch.' }
            }
            foreach ($field in 'target','archive','size','sha256') {
                if (!$feed.targets[0][$field].Equals($manifest[$field])) { throw 'Daemon manifest archive mismatch.' }
            }
            Save-Asset $assets "$stem.tar.gz.sha256"
            Save-Asset $assets "$stem.tar.gz"
            return "$stem.tar.gz"
        }
        throw 'No compatible published Windows x64 daemon release found.'
    }

    function Copy-Bundle {
        $file = Get-Item -LiteralPath $Bundle
        $name = $file.Name
        if ($file.PSIsContainer -or $name -cnotmatch '\Aao-daemon-v[0-9A-Za-z.-]+-windows-x64\.tar\.gz\z') {
            throw 'Expected a Windows x64 daemon archive.'
        }
        $stem = $name.Substring(0, $name.Length - 7)
        foreach ($part in $name,"$name.sha256","$stem.manifest.json") {
            [IO.File]::Copy((Join-Path $file.DirectoryName $part), (Join-Path $scratch $part))
        }
        return $name
    }

    function Expand-Daemon($Name) {
        $archive = Join-Path $scratch $Name
        $manifest = Read-JsonFile ($archive.Substring(0, $archive.Length - 7) + '.manifest.json')
        Assert-Build $manifest $manifest.tag
        if (!$target.Equals($manifest.target) -or !$Name.Equals($manifest.archive) -or
            $Name -cne "ao-daemon-$($manifest.tag)-windows-x64.tar.gz" -or !$manifest.sourceDate -or
            ($manifest.sourceDate -isnot [string] -and $manifest.sourceDate -isnot [datetime]) -or
            $manifest.sha256 -isnot [string] -or $manifest.sha256 -cnotmatch '\A[0-9a-f]{64}\z' -or
            $manifest.size -isnot [long] -or
            $manifest.size -le 0 -or $manifest.size -ge 9007199254740992 -or
            [IO.File]::ReadAllText("$archive.sha256").Trim() -cne "$($manifest.sha256)  $Name" -or
            (Get-Item -LiteralPath $archive).Length -ne $manifest.size -or
            (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $manifest.sha256) {
            throw 'Daemon manifest, size or SHA-256 mismatch.'
        }

        # Inspect the private copy before extraction. Only ordinary files and directories
        # under resources are allowed. Reject links, NTFS streams and Windows path aliases.
        $listing = @(& $tar -tvzf $archive)
        if ($LASTEXITCODE -or !$listing.Count -or ($listing -cnotmatch '^[-d]')) { throw 'Unsafe archive entry type.' }
        $names = @(& $tar -tzf $archive)
        if ($LASTEXITCODE -or $names.Count -ne $listing.Count) { throw 'Invalid archive listing.' }
        $seen = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
        foreach ($member in $names) {
            $path = $member.TrimEnd('/')
            if ($path -cnotmatch '\Aresources(?:/|\z)' -or !$seen.Add($path) -or
                $path -match '[\\:<>"|?*\x00-\x1f]|//|[. ](?:/|\z)|/(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:[./]|\z)') {
                throw 'Unsafe Windows archive path.'
            }
        }
        [void][IO.Directory]::CreateDirectory($stage)
        & $tar -xzf $archive -C $stage
        if ($LASTEXITCODE) { throw 'Could not extract daemon.' }
        $resources = "$stage\resources"
        $info = Read-JsonFile "$resources\BUILD_INFO.json"
        foreach ($field in 'formatVersion','tag','version','sourceCommit','sourceDate','schemaCompatibility','target') {
            if (!$manifest[$field].Equals($info[$field])) { throw 'Embedded build identity differs from manifest.' }
        }
        $identity = & "$resources\daemon\ao.exe" version
        if ($LASTEXITCODE -or "$identity" -cnotmatch $manifest.sourceCommit) { throw 'Unexpected daemon build.' }
        $acp = "$resources\acp-runtime"
        & "$acp\node\node.exe" --check "$acp\node_modules\@agentclientprotocol\claude-agent-acp\dist\acp-agent.js"
        if ($LASTEXITCODE) { throw 'Invalid bundled ACP runtime.' }
        return $manifest.tag
    }

    function Assert-PlainPath($Path, $Directory) {
        $item = Get-Item -LiteralPath $Path -Force
        if (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $item.PSIsContainer -ne $Directory) {
            throw "Unexpected installation path $Path"
        }
    }

    function Assert-Login {
        $key = if (Test-Path -LiteralPath $runKey) { Get-Item -LiteralPath $runKey }
        $existing = if ($key) { $key.GetValue($loginName) }
        if (($Update -and ($existing -ne $login -or $key.GetValueKind($loginName) -ne 'String')) -or
            (!$Update -and $null -ne $existing)) {
            throw 'Unexpected Windows login entry. Check the daemon installation.'
        }
    }

    function Install-Release($Tag, $Manual) {
        if (!$Update) {
            # Stage the whole installation so a concurrent first install cannot be overwritten.
            $fresh = "$scratch\fresh"
            [void][IO.Directory]::CreateDirectory("$fresh\data")
            [IO.File]::WriteAllText("$fresh\ao.cmd", $launcher, [Text.Encoding]::ASCII)
            if ($Manual) { [IO.File]::WriteAllText("$fresh\foreground", '') }
            [IO.Directory]::Move($stage, "$fresh\current")
            [IO.Directory]::Move($fresh, $root)
            if (!$Manual) {
                if (!(Test-Path -LiteralPath $runKey)) { [void](New-Item -Path $runKey) }
                [void](New-ItemProperty -LiteralPath $runKey -Name $loginName -Value $login -PropertyType String)
            }
            return
        }

        # Match backend/internal/datadirlock/flock_windows.go, including the byte beyond EOF.
        $lockPath = "$root\data\daemon.lock"
        if (Test-Path -LiteralPath $lockPath) { Assert-PlainPath $lockPath $false }
        $lock = [IO.File]::Open($lockPath, 'OpenOrCreate', 'ReadWrite', 'ReadWrite')
        try {
            try { $lock.Lock(1GB, 1) } catch { throw 'Stop the daemon before updating.' }
            $old = Read-JsonFile "$current\resources\BUILD_INFO.json"
            Assert-Build $old $old.tag
            if ($old.target -cne $target -or ([semver]$Tag.Substring(1)).CompareTo([semver]$old.tag.Substring(1)) -le 0) {
                throw 'Expected a newer daemon for the installed architecture.'
            }
            $backup = Join-Path $root $old.tag
            [IO.Directory]::Move($current, $backup)
            try { [IO.Directory]::Move($stage, $current) }
            catch {
                [IO.Directory]::Move($backup, $current)
                throw
            }
        } finally { $lock.Dispose() }
    }

    function Start-Daemon {
        $process = Start-Process -FilePath "$env:SystemRoot\System32\cmd.exe" -WorkingDirectory $root -WindowStyle Hidden -PassThru -ArgumentList '/d /c .\ao.cmd daemon > startup.log 2>&1'
        $timer = [Diagnostics.Stopwatch]::StartNew()
        while (!$process.HasExited -and $timer.Elapsed.TotalSeconds -lt 60) {
            $result = & $cli status --json 2>$null
            if (!$LASTEXITCODE -and $result) {
                $status = ConvertFrom-Json -InputObject "$result"
                if ($status.state -eq 'ready') {
                    if ($status.executablePath -ne "$current\resources\daemon\ao.exe") {
                        throw 'Another daemon answered the readiness check.'
                    }
                    return
                }
            }
            Start-Sleep -Milliseconds 500
        }
        throw "Startup failed. Check $root\startup.log and $root\data\daemon.log."
    }

    if (Test-Path -LiteralPath $parent) { Assert-PlainPath $parent $true }
    if ($Update) {
        foreach ($dir in $root,$current,"$root\data","$current\resources") { Assert-PlainPath $dir $true }
        Assert-PlainPath $cli $false
        if ([IO.File]::ReadAllText($cli) -cne $launcher) { throw 'Unrecognized Windows installation.' }
        $manual = Test-Path -LiteralPath "$root\foreground"
    } else {
        if (Test-Path -LiteralPath $root) { throw "Refusing to replace $root. See the Windows update instructions." }
        $manual = $Foreground.IsPresent
    }
    if (!$manual) { Assert-Login }
    $scratch = Join-Path $parent ".install-daemon-$([Guid]::NewGuid())"
    $stage = Join-Path $scratch 'stage'
    [void][IO.Directory]::CreateDirectory($scratch)
    try {
        $name = if ($Bundle) { Copy-Bundle } else { Find-Release }
        $tag = Expand-Daemon $name
        Install-Release $tag $manual
    } finally {
        [IO.Directory]::Delete($scratch, $true)
    }
    Write-Host "Installed $tag under $root"
    if ($manual) {
        Write-Host 'Start in PowerShell with & "$HOME\.ao\local-host\ao.cmd" daemon'
    } else {
        Start-Daemon
        Write-Host 'Ready. Pair with & "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only'
    }
}
