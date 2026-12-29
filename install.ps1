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
    $uri = $null
    if (-not [System.Uri]::TryCreate($url, [System.UriKind]::Absolute, [ref]$uri)) {
        Fail "invalid release URL: $url"
    }
    if ($uri.Scheme -eq 'file') {
        $localPath = $uri.LocalPath
        if (-not (Test-Path -LiteralPath $localPath -PathType Leaf)) {
            Fail "no published Release or matching asset is available at $url (the first Release may not be published yet)"
        }
        Copy-Item -LiteralPath $localPath -Destination $dest -Force
        return
    }
    if ($uri.Scheme -ne 'http' -and $uri.Scheme -ne 'https') {
        Fail "unsupported release URL scheme: $($uri.Scheme)"
    }
    try {
        [System.Net.ServicePointManager]::SecurityProtocol = [System.Net.ServicePointManager]::SecurityProtocol -bor [System.Net.SecurityProtocolType]::Tls12
    } catch {
    }
    try {
        Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $dest -ErrorAction Stop
    } catch {
        Fail "failed to download $url (no published Release or matching asset yet): $($_.Exception.Message)"
    }
}

try {
    $ProgressPreference = 'SilentlyContinue'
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
    if ([string]::IsNullOrWhiteSpace($base)) {
        Fail 'XMOCHI_RELEASE_BASE_URL is empty'
    }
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
    if ($installDir -match '^\\\\[.?]\\') {
        Fail "XMOCHI_INSTALL_DIR must not use a device path prefix"
    }
    $isDriveAbs = $installDir -match '^[A-Za-z]:[\\/]'
    $isUncAbs = $installDir -match '^\\\\[^\\/]+[\\/][^\\/]+([\\/]|$)'
    if (-not $isDriveAbs -and -not $isUncAbs) {
        Fail "XMOCHI_INSTALL_DIR must be an absolute drive path or UNC path"
    }
    try {
        $installDir = [System.IO.Path]::GetFullPath($installDir)
    } catch {
        Fail "XMOCHI_INSTALL_DIR is invalid: $($_.Exception.Message)"
    }
    if ($installDir -match '^[A-Za-z]:\\$') {
        Fail 'XMOCHI_INSTALL_DIR must not be a drive root'
    }
    $installDir = $installDir.TrimEnd([char[]]@('\', '/'))
    if ($installDir.Length -eq 0 -or $installDir -match '^[A-Za-z]:$') {
        Fail 'XMOCHI_INSTALL_DIR must not be a drive root'
    }

    $asset = "xmochi_windows_${arch}.zip"
    $stageRoot = $env:TEMP
    if ([string]::IsNullOrWhiteSpace($stageRoot)) {
        if ($env:LOCALAPPDATA) { $stageRoot = Join-Path $env:LOCALAPPDATA 'Temp' } else { $stageRoot = $HOME }
    }
    $stage = Join-Path $stageRoot ('xmochi-install-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage -Force | Out-Null
    $checksumsPath = Join-Path $stage 'checksums.txt'
    $archivePath = Join-Path $stage $asset
    Download-ReleaseFile "$base/checksums.txt" $checksumsPath
    Download-ReleaseFile "$base/$asset" $archivePath

    $hashes = @{}
    foreach ($line in (Get-Content -LiteralPath $checksumsPath)) {
        $text = [string]$line
        if ($text.EndsWith("`r")) {
            $text = $text.Substring(0, $text.Length - 1)
        }
        if ($text -eq '') { continue }
        if ($text -match '^[ \t]' -or $text -match '[ \t]$') {
            Fail 'checksums.txt is invalid (unexpected whitespace)'
        }
        if ($text -notmatch '^([0-9A-Fa-f]{64})[ \t]+\*?([^ \t]+)$') {
            Fail 'checksums.txt is invalid (expected "<sha256>  <filename>" lines)'
        }
        $hash = $Matches[1].ToLowerInvariant()
        $name = $Matches[2]
        if ($name -eq '.' -or $name -eq '..' -or $name.Contains('/') -or $name.Contains('\') -or $name.Contains('*')) {
            Fail 'checksums.txt is invalid (bad filename)'
        }
        if ($hashes.ContainsKey($name)) {
            Fail "checksums.txt has duplicate entry for $name"
        }
        $hashes[$name] = $hash
    }
    if ($hashes.Count -eq 0) {
        Fail 'checksums.txt is empty'
    }
    if (-not $hashes.ContainsKey($asset)) {
        Fail "checksums.txt has no unique entry for $asset (existing installation unchanged)"
    }
    $expected = $hashes[$asset]
    $archiveHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($archiveHash -ne $expected) {
        Fail "SHA-256 mismatch for $asset (expected $expected, got $archiveHash; existing installation unchanged)"
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $extracted = $null
    $zip = $null
    try {
        $zip = [System.IO.Compression.ZipFile]::OpenRead($archivePath)
        $entries = @($zip.Entries)
        if ($entries.Count -ne 1) {
            Fail "archive $asset must contain exactly one root file xmochi.exe (existing installation unchanged)"
        }
        $entry = $entries[0]
        if ($entry.FullName -ne 'xmochi.exe') {
            Fail "archive $asset root entry is not xmochi.exe (existing installation unchanged)"
        }
        if ($entry.Length -le 0 -or $entry.Length -gt 268435456) {
            Fail "archive $asset xmochi.exe has invalid size (existing installation unchanged)"
        }
        $unpackDir = Join-Path $stage 'unpack'
        New-Item -ItemType Directory -Path $unpackDir -Force | Out-Null
        $extracted = Join-Path $unpackDir 'xmochi.exe'
        [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $extracted, $true)
    } finally {
        if ($zip) { $zip.Dispose() }
    }
    $exItem = Get-Item -LiteralPath $extracted -Force
    if ($exItem.PSIsContainer -or (($exItem.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0)) {
        Fail "archive $asset did not extract a regular xmochi.exe (existing installation unchanged)"
    }
    $binHash = (Get-FileHash -LiteralPath $extracted -Algorithm SHA256).Hash.ToLowerInvariant()

    if (-not (Test-Path -LiteralPath $installDir -PathType Container)) {
        New-Item -ItemType Directory -Path $installDir -Force | Out-Null
    }
    $target = Join-Path $installDir 'xmochi.exe'
    if (Test-Path -LiteralPath $target) {
        $targetItem = Get-Item -LiteralPath $target -Force
        if ($targetItem.PSIsContainer) {
            Fail "install target is a directory: $target"
        }
        if (($targetItem.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
            Fail "install target is a reparse point or symlink: $target (existing installation unchanged)"
        }
    }
    $tmpBin = Join-Path $installDir ('.xmochi-install-' + [Guid]::NewGuid().ToString('N') + '.exe')
    Copy-Item -LiteralPath $extracted -Destination $tmpBin -Force
    $stagedHash = (Get-FileHash -LiteralPath $tmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($stagedHash -ne $binHash) {
        Fail 'staged executable checksum mismatch (existing installation unchanged)'
    }

    if (Test-Path -LiteralPath $target -PathType Leaf) {
        $oldPath = Join-Path $installDir ('.xmochi-old-' + [Guid]::NewGuid().ToString('N') + '.exe')
        try {
            [System.IO.File]::Move($target, $oldPath)
        } catch {
            Fail "cannot move existing executable aside: $($_.Exception.Message)"
        }
        $backup = $oldPath
        try {
            [System.IO.File]::Move($tmpBin, $target)
            $tmpBin = $null
            $installedHash = (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($installedHash -ne $binHash) {
                throw 'installed executable checksum mismatch'
            }
        } catch {
            $replaceError = $_
            if (Test-Path -LiteralPath $target) {
                Remove-Item -LiteralPath $target -Force -ErrorAction SilentlyContinue
            }
            try {
                [System.IO.File]::Move($oldPath, $target)
                $backup = $null
            } catch {
                Fail "failed to restore previous executable; it remains at $oldPath (existing installation may need manual recovery)"
            }
            throw $replaceError
        }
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
    $pathValue = [string]$env:PATH
    foreach ($entry in ($pathValue.Split(';'))) {
        if ([string]::IsNullOrWhiteSpace($entry)) { continue }
        $candidate = $entry.Trim().Trim('"').TrimEnd([char[]]@('\', '/'))
        if ($candidate.Equals($installDir, [System.StringComparison]::OrdinalIgnoreCase)) {
            $inPath = $true
            break
        }
    }
    if ($inPath) {
        Write-Output 'Verify the installation with: xmochi version'
    } else {
        Write-Output "xmochi is installed at $target, which is not in PATH."
        Write-Output 'Use it in this PowerShell session with:'
        Write-Output ('  $env:PATH = "' + $installDir + ';" + $env:PATH')
        Write-Output '  xmochi version'
        Write-Output 'To make it permanent, add that directory to your user PATH in System Environment Variables (or Windows Settings > Edit environment variables for your account).'
        Write-Output 'This script never modifies PATH or the registry. Then open a new PowerShell window and run: xmochi version'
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
