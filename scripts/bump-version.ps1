# Bump cuntrubo version and keep VERSION / internal/engine/engine.go /
# wails.json in sync.
# Usage:
#   .\scripts\bump-version.ps1                  # bump patch (0.1.0 -> 0.1.1)
#   .\scripts\bump-version.ps1 -Part minor      # bump minor
#   .\scripts\bump-version.ps1 -Part major      # bump major
#   .\scripts\bump-version.ps1 -DryRun          # print the new version only
#
# Keep this script ASCII-only for Windows PowerShell 5.1.

param(
    [ValidateSet('patch', 'minor', 'major')]
    [string]$Part = 'patch',

    [string]$Set = '',

    [string]$Root = '',

    [switch]$DryRun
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

if (-not (Test-Path -LiteralPath $versionPath -PathType Leaf)) {
    Write-Error "VERSION file not found: $versionPath"
    exit 1
}

$current = ([System.IO.File]::ReadAllText($versionPath, [System.Text.Encoding]::UTF8)).Trim()
if ($current -notmatch '^(\d+)\.(\d+)\.(\d+)$') {
    Write-Error "VERSION '$current' is not semver"
    exit 1
}

if (-not [string]::IsNullOrWhiteSpace($Set)) {
    $exact = $Set.Trim()
    if ($exact -notmatch '^\d+\.\d+\.\d+$') {
        Write-Error "-Set '$exact' is not semver (expected x.y.z)"
        exit 1
    }
    $new = $exact
} else {
    $major = [int]$Matches[1]
    $minor = [int]$Matches[2]
    $patch = [int]$Matches[3]

    switch ($Part) {
        'major' { $major++; $minor = 0; $patch = 0 }
        'minor' { $minor++; $patch = 0 }
        default { $patch++ }
    }

    $new = "$major.$minor.$patch"
}

if ($DryRun) {
    Write-Output "[dry-run] version would change: $current -> $new"
    exit 0
}

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

# 1) VERSION
[System.IO.File]::WriteAllText($versionPath, "$new`n", $utf8NoBom)

# 2) internal/engine/engine.go
$engine = [System.IO.File]::ReadAllText($enginePath, [System.Text.Encoding]::UTF8)
$engine2 = [regex]::Replace($engine, '(?m)^const Version = "[^"]*"', 'const Version = "' + $new + '"')
if ($engine2 -notmatch [regex]::Escape('const Version = "' + $new + '"')) {
    Write-Error "internal/engine/engine.go was not updated to $new"
    exit 1
}
[System.IO.File]::WriteAllText($enginePath, $engine2, $utf8NoBom)

# 3) wails.json
$wails = [System.IO.File]::ReadAllText($wailsPath, [System.Text.Encoding]::UTF8)
$wails2 = [regex]::Replace($wails, '"productVersion"\s*:\s*"[^"]*"', '"productVersion": "' + $new + '"')
if ($wails2 -notmatch [regex]::Escape('"productVersion": "' + $new + '"')) {
    Write-Error "wails.json was not updated to $new"
    exit 1
}
[System.IO.File]::WriteAllText($wailsPath, $wails2, $utf8NoBom)

Write-Output "[ok] version bumped: $current -> $new"
exit 0
