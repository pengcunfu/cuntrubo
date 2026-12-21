# Tag the current version and push it to GitHub, which triggers the
# release workflow (.github/workflows/release.yml): build Windows desktop exe +
# CLI binaries, generate latest.json, and publish the GitHub Release.
#
# Usage:
#   .\scripts\release.ps1                 # verify, tag v<version>, push branch + tag
#   .\scripts\release.ps1 -DryRun         # show what would be done
#   .\scripts\release.ps1 -NoPush         # create the local tag only
#
# Keep this script ASCII-only for Windows PowerShell 5.1.

param(
    [string]$Root = '',

    [string]$Remote = 'origin',

    [switch]$DryRun,

    [switch]$NoPush
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($Root)) {
    $root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
} else {
    $root = (Resolve-Path $Root).Path
}

function Fail([string]$Message) {
    Write-Host "[error] $Message" -ForegroundColor Red
    exit 1
}

function Step([string]$Message) {
    Write-Host "[release] $Message"
}

$verify = Join-Path $PSScriptRoot 'verify-version.ps1'
& $verify -Root $root
if ($LASTEXITCODE -ne 0) {
    Fail "version files do not agree (run verify-version.ps1)"
}

$version = ([System.IO.File]::ReadAllText((Join-Path $root 'VERSION'), [System.Text.Encoding]::UTF8)).Trim()
$tag = "v$version"

Push-Location $root
try {
    $dirty = @(& git status --porcelain)
    if ($LASTEXITCODE -ne 0) { Fail "git status failed" }
    if ($dirty.Count -gt 0) {
        Fail "working tree is not clean; commit your changes first"
    }

    $existing = @(& git tag -l $tag)
    if ($LASTEXITCODE -ne 0) { Fail "git tag -l failed" }
    if ($existing.Count -gt 0) {
        Fail "tag $tag already exists; bump the version first (make bump-version BUMP_ARGS=\"-Part patch\")"
    }

    $branch = (& git rev-parse --abbrev-ref HEAD).Trim()
    if ($LASTEXITCODE -ne 0 -or -not $branch) { Fail "cannot determine current branch" }

    Step "version : $version"
    Step "tag     : $tag"
    Step "branch  : $branch"
    Step "remote  : $Remote"

    if ($DryRun) {
        Step "dry run: would create annotated tag $tag"
        if (-not $NoPush) {
            Step "dry run: would push $branch and $tag to $Remote (triggers GitHub Actions release)"
        }
        exit 0
    }

    & git tag -a $tag -m "cuntrubo $version"
    if ($LASTEXITCODE -ne 0) { Fail "git tag failed" }
    Step "tag created: $tag"

    if ($NoPush) {
        Step "done (not pushed)"
        exit 0
    }

    & git push $Remote $branch
    if ($LASTEXITCODE -ne 0) { Fail "git push $branch failed" }
    & git push $Remote $tag
    if ($LASTEXITCODE -ne 0) { Fail "git push $tag failed" }
    Step "pushed $branch and $tag; GitHub Actions will build and publish the release"
    Step "check: https://github.com/pengcunfu/cuntrubo/actions"
} finally {
    Pop-Location
}
