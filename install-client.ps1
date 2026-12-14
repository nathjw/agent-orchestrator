# Self-contained. PowerShell 7.4 preserves the bytes of native gh redirections.
param([string]$Access = 'gh')
& {
    $ErrorActionPreference = 'Stop'
    Set-StrictMode -Version 3
    if ($PSVersionTable.PSVersion -lt [version]'7.4') { throw 'Install PowerShell 7.4+ and run this in pwsh.' }
    if (-not $IsWindows -or [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
        throw 'Unsupported platform or CPU. This installer requires Windows x64.'
    }
    if ($Access -cnotin 'gh', 'public') { throw 'Expected gh or public access.' }
    if ($Access -eq 'gh' -and !(Get-Command gh -CommandType Application -ErrorAction SilentlyContinue)) {
        throw 'Install GitHub CLI and authenticate with gh auth login.'
    }
    if ($env:AO_THIN_DATA_DIR -and ![IO.Path]::IsPathFullyQualified($env:AO_THIN_DATA_DIR)) {
        throw 'AO_THIN_DATA_DIR must be absolute.'
    }

    $publisher = 'nathanw-io/agent-orchestrator'
    $target = 'client-windows-x64'
    $stable = '\Av(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}\z'
    $root = Join-Path $HOME '.ao/client'
    $programs = [Environment]::GetFolderPath('Programs')
    if (!$programs) { throw 'Cannot find the per-user Start Menu.' }
    $shortcut = Join-Path $programs 'Orchestrator.lnk'
    $key = $env:AO_RELEASE_PUBLIC_KEY_FILE
    if (!$key) { $key = Join-Path $HOME '.ao/release.pub' }
    if (![IO.Path]::IsPathFullyQualified($key) -or ![IO.File]::Exists($key)) {
        throw 'Set AO_RELEASE_PUBLIC_KEY_FILE to a trusted RSA public PEM.'
    }
    $rsa = [Security.Cryptography.RSA]::Create()
    $rsa.ImportFromPem([IO.File]::ReadAllText($key))
    if ($rsa.KeySize -lt 3072) { throw 'Expected a trusted 3072+ bit RSA public key.' }

    function Read-JsonFile($Path) {
        ConvertFrom-Json -InputObject ([IO.File]::ReadAllText($Path, [Text.UTF8Encoding]::new($false, $true))) -AsHashtable -NoEnumerate
    }

    function Save-GitHubFile($Endpoint, $File, $Type = 'application/octet-stream') {
        $path = "repos/$publisher/releases$Endpoint"
        if ($Access -eq 'gh') {
            gh api --hostname github.com $path -H "Accept: $Type" > $File 2>$null
            if ($LASTEXITCODE) { throw 'GitHub download failed. Check gh auth status for github.com and repository access.' }
        } else {
            try {
                Invoke-WebRequest -Uri "https://api.github.com/$path" -Headers @{Accept = $Type} -OutFile $File
            } catch { throw 'Public GitHub download failed.' }
        }
    }

    function Get-Pages($Endpoint) {
        $file = Join-Path $scratch 'page.json'
        $page = 1
        do {
            Save-GitHubFile "${Endpoint}?per_page=100&page=$page" $file 'application/vnd.github+json'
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
        $file = Join-Path $scratch $Name
        Save-GitHubFile "/assets/$($Assets[$Name])" $file
        return $file
    }

    function Read-ClientFeed($Assets, $Tag) {
        $file = Save-Asset $Assets 'ao-client.json'
        $encoded = [IO.File]::ReadAllText((Save-Asset $Assets 'ao-client.json.sig')).Trim()
        $signature = [Convert]::FromBase64String($encoded)
        if ([Convert]::ToBase64String($signature) -cne $encoded -or
            !$rsa.VerifyData([IO.File]::ReadAllBytes($file), $signature, [Security.Cryptography.HashAlgorithmName]::SHA256,
                             [Security.Cryptography.RSASignaturePadding]::Pkcs1)) {
            throw 'Invalid client feed signature.'
        }
        $feed = Read-JsonFile $file
        $api = $feed.apiCompatibility
        if ($feed.formatVersion -isnot [long] -or $feed.formatVersion -ne 1 -or
            $feed.publisher -cne $publisher -or $feed.component -cne 'client' -or $feed.tag -cne $Tag -or
            $feed.version -cne $Tag.Substring(1) -or $feed.channel -cne 'stable' -or
            $feed.sourceCommit -cnotmatch '\A[0-9a-f]{40}\z' -or $feed.releaseNotes -isnot [string] -or
            !$feed.releaseNotes.Trim() -or $api.min -isnot [long] -or $api.max -isnot [long] -or
            $api.min -gt 1 -or $api.max -lt 1 -or $feed.targets -isnot [array] -or !$feed.targets.Count) {
            throw 'Invalid client feed identity or incompatible API.'
        }
        $seen = @{}
        foreach ($entry in $feed.targets) {
            $name = $entry.target
            if ($name -cnotin 'client-linux-x64','client-windows-x64','client-macos-arm64','client-macos-x64' -or
                $seen.ContainsKey($name)) { throw 'Invalid feed target.' }
            $seen[$name] = $true
            $stem = "ao-client-$Tag-$($name.Substring(7))"
            $archive = if ($name -eq 'client-linux-x64') { "$stem.tar.gz" } else { "$stem.zip" }
            if ($entry.archive -cne $archive -or $entry.size -isnot [long] -or $entry.size -le 0 -or
                $entry.size -ge 9007199254740992 -or $entry.sha256 -cnotmatch '\A[0-9a-f]{64}\z') {
                throw 'Invalid feed archive.'
            }
            foreach ($required in $archive, "$archive.sha256", "$stem.manifest.json") {
                if (!$Assets.ContainsKey($required)) { throw 'Incomplete client release assets.' }
            }
        }
        return $feed
    }

    function Compare-Tag([string]$Left, [string]$Right) {
        $a = $Left.Substring(1).Split('.')
        $b = $Right.Substring(1).Split('.')
        foreach ($i in 0..2) {
            $order = ([bigint]$a[$i]).CompareTo([bigint]$b[$i])
            if ($order) { return $order }
        }
        return 0
    }

    function Find-Client {
        $releases = @{}
        foreach ($row in Get-Pages '') {
            if ($row.draft -or $row.tag_name -cnotmatch $stable) { continue }
            if ($row.prerelease -isnot [bool] -or $row.prerelease -or $releases.ContainsKey($row.tag_name)) {
                throw 'Ambiguous or inconsistent stable release.'
            }
            $releases[$row.tag_name] = $row.id
        }
        $tags = [Collections.Generic.List[string]]::new()
        foreach ($tag in $releases.Keys) { $tags.Add($tag) }
        $tags.Sort([Comparison[string]]{ param($a, $b) Compare-Tag $b $a })
        foreach ($tag in $tags) {
            $assets = [hashtable]::new([StringComparer]::Ordinal)
            foreach ($row in Get-Pages "/$($releases[$tag])/assets") {
                if ($row.name -cnotmatch '^ao-client(-|\.json)') { continue }
                if ($assets.ContainsKey($row.name) -or $row.state -cne 'uploaded') { throw 'Invalid GitHub asset.' }
                $assets[$row.name] = $row.id
            }
            if (!$assets.Count) { continue }
            if (!$assets.ContainsKey('ao-client.json') -or !$assets.ContainsKey('ao-client.json.sig')) {
                throw 'Incomplete client feed.'
            }
            $feed = Read-ClientFeed $assets $tag
            foreach ($entry in $feed.targets) {
                if ($entry.target -ceq $target) { return @{Feed=$feed; Entry=$entry; Assets=$assets} }
            }
        }
        throw 'No matching stable Windows x64 client release.'
    }

    function Assert-PlainPath($Path, $Directory = $false) {
        $item = Get-Item -LiteralPath $Path -Force
        if (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $item.PSIsContainer -ne $Directory -or
            (!$Directory -and !$item.Length)) { throw "Invalid managed client path $Path" }
    }

    function Read-Build($Package, $Tag) {
        Assert-PlainPath $Package $true
        foreach ($name in 'BUILD_INFO.json','run-thin-client.cmd','frontend/out/ao-remote-win32-x64/ao-remote.exe',
                 'frontend/out/ao-remote-win32-x64/resources/app.asar') {
            Assert-PlainPath (Join-Path $Package $name)
        }
        $info = Read-JsonFile (Join-Path $Package 'BUILD_INFO.json')
        if ($info.profile -cne 'remote-only' -or $info.target -cne $target -or $info.tag -cne $Tag -or
            $info.version -cne $Tag.Substring(1) -or $info.formatVersion -isnot [long] -or $info.formatVersion -ne 1 -or
            $info.sourceCommit -cnotmatch '\A[0-9a-f]{40}\z') { throw 'Wrong client build identity.' }
        return $info
    }

    function Expand-Client($Release) {
        $feed = $Release.Feed
        $entry = $Release.Entry
        $name = $entry.archive
        $stem = $name.Substring(0, $name.Length - 4)
        $manifest = Read-JsonFile (Save-Asset $Release.Assets "$stem.manifest.json")
        $checksum = [IO.File]::ReadAllText((Save-Asset $Release.Assets "$name.sha256")).Trim()
        if ($manifest.formatVersion -isnot [long] -or $manifest.size -isnot [long] -or
            $manifest.schemaCompatibility -cnotmatch '\Aao-sqlite-[0-9a-f]{40}\z' -or !$manifest.sourceDate -or
            $checksum -cne "$($entry.sha256)  $name") { throw 'Client manifest or checksum mismatch.' }
        foreach ($field in 'formatVersion','tag','version','sourceCommit') {
            if (!$feed[$field].Equals($manifest[$field])) { throw 'Client manifest identity mismatch.' }
        }
        foreach ($field in 'target','archive','sha256','size') {
            if (!$entry[$field].Equals($manifest[$field])) { throw 'Client manifest archive mismatch.' }
        }
        $archive = Save-Asset $Release.Assets $name
        if ((Get-Item -LiteralPath $archive).Length -ne $entry.size -or
            (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $entry.sha256) {
            throw 'Client archive digest or size mismatch.'
        }
        $stage = Join-Path $scratch 'extract'
        [IO.Compression.ZipFile]::ExtractToDirectory($archive, $stage)
        $package = Join-Path $stage $stem
        $info = Read-Build $package $feed.tag
        foreach ($field in 'sourceCommit','sourceDate','schemaCompatibility') {
            if (!$manifest[$field].Equals($info[$field])) { throw 'Embedded build identity differs from manifest.' }
        }
        foreach ($file in 'ao-client.json','ao-client.json.sig') {
            [IO.File]::Move((Join-Path $scratch $file), (Join-Path $package $file))
        }
        return $package
    }

    $marker = @{formatVersion=1L; managedBy='ao-client'; publisher=$publisher; channel='stable'; target=$target; access=$Access}
    $current = $null
    if (Test-Path -LiteralPath $root) {
        Assert-PlainPath $root $true
        Assert-PlainPath "$root/releases" $true
        foreach ($name in 'install.json','versions','launch.cmd') { Assert-PlainPath "$root/$name" }
        if (Test-Path -LiteralPath "$root/.git") { throw 'Refusing source checkout.' }
        $existing = Read-JsonFile "$root/install.json"
        foreach ($field in $marker.Keys) {
            if ($null -eq $existing[$field] -or !$existing[$field].Equals($marker[$field])) { throw "Refusing unrelated or incompatible installation at $root" }
        }
        $original = [IO.File]::ReadAllText("$root/versions")
        $versions = [IO.File]::ReadAllLines("$root/versions")
        if ($versions.Length -notin 1,2 -or ($versions -cnotmatch $stable).Length) { throw 'Invalid managed versions.' }
        $current = $versions[0]
        $installed = Read-Build "$root/releases/$current" $current
    } elseif (Test-Path -LiteralPath $shortcut) { throw "Refusing existing shortcut $shortcut" }

    $scratch = Join-Path $HOME ".ao/.install-client-$([Guid]::NewGuid())"
    [void][IO.Directory]::CreateDirectory($scratch)
    try {
        $release = Find-Client
        $tag = $release.Feed.tag
        if ($current) {
            if ((Compare-Tag $tag $current) -lt 0) { throw 'Refusing client downgrade.' }
            if ($tag -ceq $current) {
                if ($installed.sourceCommit -cne $release.Feed.sourceCommit -or
                    (Get-FileHash -LiteralPath "$root/releases/$tag/ao-client.json").Hash -ne
                    (Get-FileHash -LiteralPath "$scratch/ao-client.json").Hash) { throw 'Conflicting installed release.' }
                Write-Host "Orchestrator $tag is already installed."
                return
            }
        }
        $package = Expand-Client $release
        $destination = if ($current) { $root } else { "$scratch/client" }
        if (!$current) {
            [void][IO.Directory]::CreateDirectory("$destination/releases")
            $marker | ConvertTo-Json | Set-Content -LiteralPath "$destination/install.json" -Encoding utf8NoBOM
            @'
@echo off
setlocal DisableDelayedExpansion
set "AO_MANAGED_CLIENT_ROOT=%~dp0."
set "AO_CLIENT_TAG="
set /p "AO_CLIENT_TAG="<"%~dp0versions"
set AO_CLIENT_TAG | %SystemRoot%\System32\findstr.exe /r /x "AO_CLIENT_TAG=v[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*" >nul || exit /b 1
"%~dp0releases\%AO_CLIENT_TAG%\run-thin-client.cmd" %*
'@ | Set-Content -LiteralPath "$destination/launch.cmd" -Encoding ascii
        }
        $text = "$tag`n"
        if ($current) { $text += "$current`n" }
        [IO.File]::WriteAllText("$scratch/versions", $text)
        $lock = Join-Path $destination '.activate'
        [void][IO.Directory]::CreateDirectory("$scratch/lock")
        [IO.Directory]::Move("$scratch/lock", $lock)
        try {
            if ($current -and [IO.File]::ReadAllText("$root/versions") -cne $original) {
                throw 'Client changed during download. Retry.'
            }
            [IO.Directory]::Move($package, "$destination/releases/$tag")
            try { [IO.File]::Move("$scratch/versions", "$destination/versions", $true) }
            catch { [IO.Directory]::Move("$destination/releases/$tag", $package); throw }
        } finally { [IO.Directory]::Delete($lock) }
        if (!$current) {
            $link = (New-Object -ComObject WScript.Shell).CreateShortcut("$scratch/Orchestrator.lnk")
            $link.TargetPath = Join-Path $root 'launch.cmd'
            $link.WorkingDirectory = $root
            $link.IconLocation = "$root\releases\$tag\frontend\out\ao-remote-win32-x64\ao-remote.exe,0"
            $link.Save()
            [IO.File]::Move("$scratch/Orchestrator.lnk", $shortcut)
            try { [IO.Directory]::Move($destination, $root) }
            catch { [IO.File]::Delete($shortcut); throw }
        }
        Write-Host "Installed Orchestrator $tag. Open Orchestrator in Start or run $root\launch.cmd."
        Write-Host 'Add your independently managed daemon under Remote hosts and pair it.'
    } finally {
        $rsa.Dispose()
        [IO.Directory]::Delete($scratch, $true)
    }
}
