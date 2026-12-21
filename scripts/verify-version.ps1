# Check that VERSION / internal/engine/engine.go / wails.json agree.
# Usage: .\scripts\verify-version.ps1
#
# Keep this script ASCII-only for Windows PowerShell 5.1.

param(
    [string]$Root = ''
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($Root)) {
    $root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
} else {
    $root = (Resolve-Path $Root).Path
}

$versionPath = Join-Path $root 'VERSION'
$enginePath = Join-Path $root 'internal\engine\engine.go'
$wailsPath = Join-Path $root 'wails.json'

$version = ([System.IO.File]::ReadAllText($versionPath, [System.Text.Encoding]::UTF8)).Trim()
if ($version -notmatch '^\d+\.\d+\.\d+$') {
    Write-Error "VERSION '$version' is not semver"
    exit 1
}

$engine = [System.IO.File]::ReadAllText($enginePath, [System.Text.Encoding]::UTF8)
if ($engine -notmatch ('const Version = "' + [regex]::Escape($version) + '"')) {
    Write-Error "internal/engine/engine.go Version does not match VERSION ($version)"
    exit 1
}

$wails = [System.IO.File]::ReadAllText($wailsPath, [System.Text.Encoding]::UTF8)
if ($wails -notmatch ('"productVersion"\s*:\s*"' + [regex]::Escape($version) + '"')) {
    Write-Error "wails.json productVersion does not match VERSION ($version)"
    exit 1
}

Write-Output "[ok] version files agree: $version"
exit 0
