# Self-contained bootstrap for Windows x64. Run with PowerShell 7 or later.
[CmdletBinding(DefaultParameterSetName='Release')]
param(
    [Parameter(ParameterSetName='Release', Position=0)]
    [ValidateSet('public','gh')][string]$Access = 'public',
    [Parameter(ParameterSetName='Release')][Alias('Tag')][string]$Version,
    [Parameter(ParameterSetName='Bundle', Mandatory)][string]$Bundle,
    [Parameter(ParameterSetName='Release')][Parameter(ParameterSetName='Bundle')][switch]$Update,
    [Parameter(ParameterSetName='Release')][Parameter(ParameterSetName='Bundle')][switch]$Foreground,
    # Private handoff from the running daemon. Never accept a URL or command.
    [Parameter(ParameterSetName='Worker', Mandatory)][guid]$Transaction,
    [Parameter(ParameterSetName='Worker', Mandatory)][int]$DaemonPID,
    [Parameter(ParameterSetName='Worker', Mandatory)][string]$FromTag,
    [Parameter(ParameterSetName='Worker', Mandatory)][string]$ExpectedTag,
    [Parameter(ParameterSetName='Worker', Mandatory)][string]$ExpectedSHA256,
    [Parameter(ParameterSetName='Worker', Mandatory)][string]$ExpectedCommit,
    [Parameter(ParameterSetName='Worker', Mandatory)][string]$ExpectedSchema,
    [Parameter(ParameterSetName='Worker')][switch]$VerifyOnly
)

$worker = $PSCmdlet.ParameterSetName -eq 'Worker'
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
    if ($worker) {
        if ($ExpectedTag -cnotmatch $tagPattern -or $ExpectedTag.Contains('-') -or $FromTag -cnotmatch $tagPattern -or
            ([semver]$ExpectedTag.Substring(1)).CompareTo([semver]$FromTag.Substring(1)) -le 0) {
            throw 'Invalid Windows update selection.'
        }
        $Update = $true
        $Bundle = "$root\.ao-update-$Transaction\ao-daemon-$ExpectedTag-windows-x64.tar.gz"
    }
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
    $managedLauncher = $launcher.Replace('set "AO_DAEMON_UPDATE_MODE=pinned"', 'if not defined AO_DAEMON_UPDATE_MODE set "AO_DAEMON_UPDATE_MODE=windows"')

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
        $start = [Diagnostics.ProcessStartInfo]::new((Get-Command gh.exe -CommandType Application | Select-Object -First 1).Source)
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
        $file = Join-Path $scratch $Name
        $asset = $Assets[$Name]
        Save-GitHubFile "/assets/$($asset.id)" $file
        $hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant()
        if (!"sha256:$hash".Equals($asset.digest)) { throw "GitHub SHA-256 mismatch for $Name" }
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
            if (!$true.Equals($row['immutable'])) { continue }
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
                $assets[$row.name] = $row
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
        if ($worker -and (!$ExpectedSHA256.Equals($manifest.sha256) -or !$ExpectedTag.Equals($manifest.tag) -or
            !$ExpectedSchema.Equals($manifest.schemaCompatibility) -or !$ExpectedCommit.Equals($manifest.sourceCommit))) {
            throw 'The staged release differs from the selected update.'
        }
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
        if (Test-Path -LiteralPath "$resources\local-install.json") { throw 'Unexpected installation receipt in archive.' }
        $info = Read-JsonFile "$resources\BUILD_INFO.json"
        foreach ($field in 'formatVersion','tag','version','sourceCommit','sourceDate','schemaCompatibility','target') {
            if (!$manifest[$field].Equals($info[$field])) { throw 'Embedded build identity differs from manifest.' }
        }
        $identity = & "$resources\daemon\ao.exe" version
        if ($LASTEXITCODE -or !"$identity".StartsWith("$($manifest.version) commit $($manifest.sourceCommit)")) { throw 'Unexpected daemon build.' }
        $acp = "$resources\acp-runtime"
        & "$acp\node\node.exe" --check "$acp\node_modules\@agentclientprotocol\claude-agent-acp\dist\acp-agent.js"
        if ($LASTEXITCODE) { throw 'Invalid bundled ACP runtime.' }
        return $manifest
    }

    function Write-Receipt($Manifest) {
        $resources = "$stage\resources"
        $receipt = @{
            managedBy = 'release'
            access = $Access
            tag = $Manifest.tag
            sourceCommit = $Manifest.sourceCommit
            compatibility = $Manifest.schemaCompatibility
            bundleSHA256 = $Manifest.sha256
            daemonSHA256 = (Get-FileHash -LiteralPath "$resources\daemon\ao.exe").Hash.ToLowerInvariant()
            helperSHA256 = (Get-FileHash -LiteralPath "$resources\install\install-daemon.ps1").Hash.ToLowerInvariant()
            launcherSHA256 = (Get-FileHash -LiteralPath "$scratch\ao.cmd").Hash.ToLowerInvariant()
        }
        [IO.File]::WriteAllText("$resources\local-install.json", ($receipt | ConvertTo-Json))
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

    function Write-Phase($Phase) {
        $record.phase = $Phase
        [IO.File]::WriteAllText("$scratch\status.json", ($record | ConvertTo-Json))
        [IO.File]::Move("$scratch\status.json", "$root\update-status.json", $true)
    }

    function Backup-State {
        # The daemon has exited and we hold its data lock. Keep SQLite's
        # journal alongside the database if shutdown left one behind.
        $data = "$root\data"
        $saved = $record.backup
        if (Test-Path -LiteralPath "$data\private-update-backups") { Assert-PlainPath "$data\private-update-backups" $true }
        if (Test-Path -LiteralPath $saved) { throw 'Update backup already exists.' }
        [void][IO.Directory]::CreateDirectory("$saved\mobile")
        Assert-PlainPath "$data\ao.db" $false
        Assert-PlainPath "$data\mobile" $true
        Assert-PlainPath "$data\mobile\identity.json" $false
        foreach ($name in 'ao.db','ao.db-wal','ao.db-journal','settings.json','config.json','config.yaml',
                'provider-api-keys-device.json','provider-api-keys-device-user.json',
                'mobile\identity.json','mobile\config.json','mobile\access-devices.json') {
            if (Test-Path -LiteralPath "$data\$name") {
                Assert-PlainPath "$data\$name" $false
                [IO.File]::Copy("$data\$name", "$saved\$name")
            }
        }
    }

    function Get-DeviceKeys($Path) {
        $registry = Read-JsonFile $Path
        @($registry.devices | Sort-Object id | ForEach-Object { "$($_.id):$($_.tokenHash)" }) -join ','
    }

    function Assert-Pairing {
        $saved = "$($record.backup)\mobile"
        $mobile = "$root\data\mobile"
        $identity = (Read-JsonFile "$saved\identity.json").hostId
        if (!$identity -or $identity -cne (Read-JsonFile "$mobile\identity.json").hostId) { throw 'Host identity changed.' }
        if ((Test-Path -LiteralPath "$saved\access-devices.json") -and
            (Get-DeviceKeys "$saved\access-devices.json") -cne (Get-DeviceKeys "$mobile\access-devices.json")) {
            throw 'Paired devices changed.'
        }
        if (!(Test-Path -LiteralPath "$saved\config.json")) { return }
        $config = Read-JsonFile "$saved\config.json"
        $active = Read-JsonFile "$mobile\config.json"
        foreach ($key in 'enabled','loopbackOnly','lastPort','requireDeviceCredentials','password') {
            if ($config[$key] -cne $active[$key]) { throw 'Pairing configuration changed.' }
        }
        if (!$config.enabled) { return }
        $base = "http://127.0.0.1:$([int]$config.lastPort)/api/v1"
        $probe = Invoke-RestMethod "$base/identity" -NoProxy -MaximumRedirection 0 -TimeoutSec 3
        $anonymous = Invoke-WebRequest "$base/projects" -NoProxy -MaximumRedirection 0 -TimeoutSec 3 -SkipHttpErrorCheck
        if ($probe.hostId -cne $identity -or $probe.apiVersion -ne 1 -or $anonymous.StatusCode -ne 401) {
            throw 'Paired endpoint verification failed.'
        }
    }

    function Open-DataLock {
        # Match backend/internal/datadirlock/flock_windows.go, including the byte beyond EOF.
        $path = "$root\data\daemon.lock"
        if (Test-Path -LiteralPath $path) { Assert-PlainPath $path $false }
        $lock = [IO.File]::Open($path, 'OpenOrCreate', 'ReadWrite', 'ReadWrite')
        try { $lock.Lock(1GB, 1) } catch { $lock.Dispose(); throw 'Stop the daemon before updating.' }
        return $lock
    }

    function Install-Release($Tag, $Manual) {
        if (!$Update) {
            # Stage the whole installation so a concurrent first install cannot be overwritten.
            $fresh = "$scratch\fresh"
            [void][IO.Directory]::CreateDirectory("$fresh\data")
            [IO.File]::Move("$scratch\ao.cmd", "$fresh\ao.cmd")
            if ($Manual) { [IO.File]::WriteAllText("$fresh\foreground", '') }
            [IO.Directory]::Move($stage, "$fresh\current")
            [IO.Directory]::Move($fresh, $root)
            if (!$Manual) {
                if (!(Test-Path -LiteralPath $runKey)) { [void](New-Item -Path $runKey) }
                [void](New-ItemProperty -LiteralPath $runKey -Name $loginName -Value $login -PropertyType String)
            }
            return
        }

        $lock = Open-DataLock
        try {
            $old = Read-JsonFile "$current\resources\BUILD_INFO.json"
            Assert-Build $old $old.tag
            if ($old.target -cne $target -or ([semver]$Tag.Substring(1)).CompareTo([semver]$old.tag.Substring(1)) -le 0) {
                throw 'Expected a newer daemon for the installed architecture.'
            }
            if ($worker -and $old.tag -cne $FromTag) { throw 'Active release changed during update.' }
            $backup = if ($worker) { "$root\previous-$Transaction" } else { Join-Path $root $old.tag }
            if ($worker) {
                Write-Phase 'backing-up'
                Backup-State
                Write-Phase 'switching'
            }
            [IO.Directory]::Move($current, $backup)
            try {
                [IO.Directory]::Move($stage, $current)
                if (!$worker) { [IO.File]::Move("$scratch\ao.cmd", $cli, $true) }
            }
            catch {
                if ([IO.Directory]::Exists($current)) { [IO.Directory]::Move($current, $stage) }
                [IO.Directory]::Move($backup, $current)
                throw
            }
        } finally { $lock.Dispose() }
    }

    function Test-Owner($Status, $ProcessId) {
        return $Status.pid -eq $ProcessId -and $Status.executablePath -eq "$current\resources\daemon\ao.exe" -and
            $Status.dataDir -eq "$root\data" -and $Status.runFile -eq "$root\running.json"
    }

    function Stop-OwnedDaemon($ProcessId) {
        $status = & $cli status --json | ConvertFrom-Json
        if ($LASTEXITCODE -or !(Test-Owner $status $ProcessId)) { throw 'Cannot confirm daemon ownership.' }
        & $cli stop --timeout 120s | Out-Null
        if ($LASTEXITCODE) { throw 'Could not confirm daemon shutdown.' }
    }

    function Start-Daemon {
        if ($worker) {
            # Start the binary directly to retain the exact PID. The worker
            # inherited the managed launcher's data, run-file and ACP paths.
            $start = [Diagnostics.ProcessStartInfo]::new("$current\resources\daemon\ao.exe", 'daemon')
            $start.WorkingDirectory = $root
            $start.UseShellExecute = $false
            $start.CreateNoWindow = $true
            $running.process = $process = [Diagnostics.Process]::Start($start)
        } else {
            $process = Start-Process -FilePath "$env:SystemRoot\System32\cmd.exe" -WorkingDirectory $root -WindowStyle Hidden -PassThru -ArgumentList '/d /c .\ao.cmd daemon > startup.log 2>&1'
        }
        $timer = [Diagnostics.Stopwatch]::StartNew()
        while (!$process.HasExited -and $timer.Elapsed.TotalSeconds -lt 60) {
            $result = & $cli status --json 2>$null
            if (!$LASTEXITCODE -and $result) {
                $status = ConvertFrom-Json -InputObject "$result"
                if ($status.state -eq 'ready') {
                    if ($status.executablePath -ne "$current\resources\daemon\ao.exe" -or
                        ($worker -and !(Test-Owner $status $process.Id))) {
                        throw 'Another daemon answered the readiness check.'
                    }
                    if ($worker) { Assert-Pairing }
                    return
                }
            }
            Start-Sleep -Milliseconds 500
        }
        throw "Startup failed. Check $root\startup.log and $root\data\daemon.log."
    }

    function Invoke-Switch {
        $old = Read-JsonFile "$current\resources\BUILD_INFO.json"
        Assert-Build $old $FromTag
        if ($old.target -cne $target -or $old.schemaCompatibility -cne $installed.compatibility -or
            $old.sourceCommit -cne $installed.sourceCommit -or (Test-Path -LiteralPath $record.previous)) {
            throw 'Unexpected active Windows release.'
        }
        $running = @{process = $null}
        Write-Phase 'stopping'
        Stop-OwnedDaemon $DaemonPID
        $switched = $false
        try {
            Install-Release $ExpectedTag $false
            $switched = $true
            Write-Phase 'starting'
            Start-Daemon
            Write-Phase 'ready'
        } catch {
            $failure = $_
            try {
                if ($running.process -and !$running.process.HasExited) { Stop-OwnedDaemon $running.process.Id }
                if ($running.process -and $old.schemaCompatibility -cne $ExpectedSchema) {
                    throw 'Restore the matching database backup before downgrading.'
                }
                Write-Phase 'rolling-back'
                $lock = Open-DataLock
                try {
                    if ($switched) {
                        [IO.Directory]::Move($current, "$root\failed-$Transaction")
                        [IO.Directory]::Move($record.previous, $current)
                    }
                } finally { $lock.Dispose() }
                Start-Daemon
                Write-Phase 'rolled-back'
            } catch {
                Write-Phase 'recovery-required'
                throw
            }
            throw $failure
        }
    }

    if (Test-Path -LiteralPath $parent) { Assert-PlainPath $parent $true }
    if ($Update) {
        foreach ($dir in $root,$current,"$root\data","$current\resources") { Assert-PlainPath $dir $true }
        Assert-PlainPath $cli $false
        $installedLauncher = [IO.File]::ReadAllText($cli)
        if ($installedLauncher -cnotin $launcher,$managedLauncher) { throw 'Unrecognized Windows installation.' }
        $manual = Test-Path -LiteralPath "$root\foreground"
        if ($worker) {
            $installed = Read-JsonFile "$current\resources\local-install.json"
            if ($manual -or $installedLauncher -cne $managedLauncher -or $installed.managedBy -cne 'release' -or
                $installed.tag -cne $FromTag -or $installed.access -cnotin 'public','gh' -or
                $env:AO_DAEMON_UPDATE_MODE -cne 'windows' -or $env:AO_DATA_DIR -ne "$root\data" -or
                $env:AO_RUN_FILE -ne "$root\running.json") { throw 'Not a managed Windows release.' }
            $Access = $installed.access
        }
    } else {
        if (Test-Path -LiteralPath $root) { throw "Refusing to replace $root. See the Windows update instructions." }
        $manual = $Foreground.IsPresent
    }
    if (!$manual) { Assert-Login }
    # Keep any interrupted verification inside the transaction that Clean owns.
    $scratchParent = if ($worker) { Split-Path -Parent $Bundle } else { $parent }
    if ($worker) { Assert-PlainPath $scratchParent $true }
    $scratch = Join-Path $scratchParent ".install-daemon-$([Guid]::NewGuid())"
    $stage = Join-Path $scratch 'stage'
    [void][IO.Directory]::CreateDirectory($scratch)
    $deploy = $null
    try {
        if ($Update) {
            $deploy = [IO.File]::Open("$root\.deploy.lock", 'OpenOrCreate', 'ReadWrite', 'None')
        }
        if ($worker -and !$VerifyOnly) {
            $record = @{
                transaction = "$Transaction"
                tag = $ExpectedTag
                previous = "$root\previous-$Transaction"
                backup = "$root\data\private-update-backups\$Transaction"
            }
        }
        try {
            $name = if ($Bundle) { Copy-Bundle } else { Find-Release }
            $manifest = Expand-Daemon $name
            $tag = $manifest.tag
            $managed = $worker -or (!$manual -and !$Bundle -and (Test-Path -LiteralPath "$stage\resources\install\install-daemon.ps1"))
            $nextLauncher = if ($managed) { $managedLauncher } else { $launcher }
            [IO.File]::WriteAllText("$scratch\ao.cmd", $nextLauncher, [Text.Encoding]::ASCII)
            if ($managed) { Write-Receipt $manifest }
        } catch {
            if ($worker -and !$VerifyOnly) { Write-Phase 'rejected' }
            throw
        }
        if ($worker) {
            if ($VerifyOnly) { return }
            Invoke-Switch
            return
        }
        Install-Release $tag $manual
    } finally {
        try { [IO.Directory]::Delete($scratch, $true) }
        finally { if ($deploy) { $deploy.Dispose() } }
    }
    Write-Host "Installed $tag under $root"
    if ($manual) {
        Write-Host 'Start in PowerShell with & "$HOME\.ao\local-host\ao.cmd" daemon'
    } else {
        Start-Daemon
        Write-Host 'Ready. Pair with & "$HOME\.ao\local-host\ao.cmd" remote-host enable --loopback-only'
    }
}
