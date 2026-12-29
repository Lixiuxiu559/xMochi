#requires -Version 5.1
# xMochi one-click installer for Windows (PowerShell 5.1+).
# Downloads the latest formal GitHub Release asset, verifies SHA-256 against
# checksums.txt, and installs xmochi.exe into a user-writable directory.
# No administrator privileges are required and PATH/registry are never edited.

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$exitCode = 0
$stage = $null
$tmpBin = $null
$backup = $null

function Fail([string]$message) {
    throw $message
}

function Download-ReleaseFile([string]$url, [string]$dest) {
    if ($url.StartsWith('file://', [System.StringComparison]::OrdinalIgnoreCase)) {
        $localPath = ([System.Uri]$url).LocalPath
        if (-not (Test-Path -LiteralPath $localPath -PathType Leaf)) {
            Fail "no published Release or matching asset is available at $url (the first Release may not be published yet)"
        }
        Copy-Item -LiteralPath $localPath -Destination $dest -Force
        return
    }
    try {
        Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $dest -ErrorAction Stop
    } catch {
        Fail "failed to download $url (no published Release or matching asset yet): $($_.Exception.Message)"
    }
}

try {
    if ($args.Count -ne 0) {
        Fail 'unexpected arguments; run .\install.ps1 with no arguments'
    }
    if ($env:OS -ne 'Windows_NT') {
        Fail "unsupported operating system; install.ps1 supports Windows only"
    }
    $rawArch = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) {
        $rawArch = $env:PROCESSOR_ARCHITEW6432
    }
    switch (($rawArch + '').ToUpperInvariant()) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { Fail "unsupported Windows architecture: $rawArch (supported: AMD64, ARM64)" }
    }

    $base = $env:XMOCHI_RELEASE_BASE_URL
    if ([string]::IsNullOrWhiteSpace($base)) {
        $base = 'https://github.com/Lixiuxiu559/xMochi/releases/latest/download'
    }
    $base = $base.TrimEnd('/')
    $installDir = $env:XMOCHI_INSTALL_DIR
    if ([string]::IsNullOrWhiteSpace($installDir)) {
        if ($env:LOCALAPPDATA) {
            $installDir = Join-Path $env:LOCALAPPDATA 'Programs\xmochi\bin'
        } elseif ($HOME) {
            $installDir = Join-Path $HOME '.local\bin'
        } else {
            Fail 'cannot determine a user installation directory'
        }
    }
    if (-not [System.IO.Path]::IsPathRooted($installDir)) {
        Fail "XMOCHI_INSTALL_DIR must be an absolute path"
    }
    $installDir = $installDir.TrimEnd([char[]]@('\', '/'))

    $asset = "xmochi_windows_${arch}.zip"
    $stageRoot = if ($env:LOCALAPPDATA) { Join-Path $env:LOCALAPPDATA 'Temp' } else { $HOME }
    $stage = Join-Path $stageRoot ('xmochi-install-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage -Force | Out-Null
    $checksumsPath = Join-Path $stage 'checksums.txt'
    $archivePath = Join-Path $stage $asset
    Download-ReleaseFile "$base/checksums.txt" $checksumsPath
    Download-ReleaseFile "$base/$asset" $archivePath

    $expected = $null
    $entryCount = 0
    foreach ($line in (Get-Content -LiteralPath $checksumsPath)) {
        $text = $line.Trim()
        if ($text -eq '') { continue }
        if ($text -notmatch '^([0-9A-Fa-f]{64})\s+\*?([^\s]+)$') {
            Fail 'checksums.txt is invalid (expected "<sha256>  <filename>" lines)'
        }
        if ($Matches[2] -eq $asset) {
            $expected = $Matches[1].ToLowerInvariant()
            $entryCount++
        }
    }
    if ($entryCount -ne 1 -or [string]::IsNullOrWhiteSpace($expected)) {
        Fail "checksums.txt has no unique entry for $asset (existing installation unchanged)"
    }
    $archiveHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($archiveHash -ne $expected) {
        Fail "SHA-256 mismatch for $asset (expected $expected, got $archiveHash; existing installation unchanged)"
    }

    $unpackDir = Join-Path $stage 'unpack'
    Expand-Archive -LiteralPath $archivePath -DestinationPath $unpackDir -Force
    $extracted = Join-Path $unpackDir 'xmochi.exe'
    if (-not (Test-Path -LiteralPath $extracted -PathType Leaf)) {
        Fail "archive $asset does not contain xmochi.exe (existing installation unchanged)"
    }
    $binHash = (Get-FileHash -LiteralPath $extracted -Algorithm SHA256).Hash.ToLowerInvariant()

    if (-not (Test-Path -LiteralPath $installDir -PathType Container)) {
        New-Item -ItemType Directory -Path $installDir -Force | Out-Null
    }
    $target = Join-Path $installDir 'xmochi.exe'
    if (Test-Path -LiteralPath $target -PathType Container) {
        Fail "install target is a directory: $target"
    }
    $tmpBin = Join-Path $installDir ('.xmochi-install-' + [Guid]::NewGuid().ToString('N') + '.exe')
    Copy-Item -LiteralPath $extracted -Destination $tmpBin -Force
    $stagedHash = (Get-FileHash -LiteralPath $tmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($stagedHash -ne $binHash) {
        Fail 'staged executable checksum mismatch (existing installation unchanged)'
    }

    if (Test-Path -LiteralPath $target -PathType Leaf) {
        $oldPath = Join-Path $installDir ('.xmochi-old-' + [Guid]::NewGuid().ToString('N') + '.exe')
        [System.IO.File]::Move($target, $oldPath)
        try {
            [System.IO.File]::Move($tmpBin, $target)
            $tmpBin = $null
            $installedHash = (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($installedHash -ne $binHash) {
                throw 'installed executable checksum mismatch'
            }
        } catch {
            if (Test-Path -LiteralPath $target) {
                Remove-Item -LiteralPath $target -Force -ErrorAction SilentlyContinue
            }
            try {
                [System.IO.File]::Move($oldPath, $target)
            } catch {
                Fail "failed to restore previous executable; it remains at $oldPath (existing installation may need manual recovery)"
            }
            throw
        }
        $backup = $oldPath
    } else {
        [System.IO.File]::Move($tmpBin, $target)
        $tmpBin = $null
        $installedHash = (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($installedHash -ne $binHash) {
            Remove-Item -LiteralPath $target -Force -ErrorAction SilentlyContinue
            Fail 'installed executable checksum mismatch (existing installation unchanged)'
        }
    }

    if ($backup -and (Test-Path -LiteralPath $backup)) {
        try {
            Remove-Item -LiteralPath $backup -Force -ErrorAction Stop
            $backup = $null
        } catch {
            [Console]::Error.WriteLine("warning: previous executable could not be removed yet; it remains at $backup and can be deleted after exiting xmochi")
        }
    }

    Write-Output "installed xmochi to $target"
    Write-Output "sha256: $expected"
    $inPath = $false
    foreach ($entry in (($env:PATH + '').Split(';'))) {
        if ([string]::IsNullOrWhiteSpace($entry)) { continue }
        if ($entry.TrimEnd([char[]]@('\', '/')).Equals($installDir, [System.StringComparison]::OrdinalIgnoreCase)) {
            $inPath = $true
            break
        }
    }
    if (-not $inPath) {
        Write-Output "$installDir is not in PATH. Add it to PATH for this session with:"
        Write-Output ('  $env:PATH = "' + $installDir + ';" + $env:PATH')
        Write-Output 'To make it permanent, add that directory to your user PATH in System Environment Variables (this script does not modify PATH or the registry).'
    }
} catch {
    [Console]::Error.WriteLine('error: ' + $_.Exception.Message)
    $exitCode = 2
} finally {
    if ($stage -and (Test-Path -LiteralPath $stage)) {
        Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
    }
    if ($tmpBin -and (Test-Path -LiteralPath $tmpBin)) {
        Remove-Item -LiteralPath $tmpBin -Force -ErrorAction SilentlyContinue
    }
}
exit $exitCode
