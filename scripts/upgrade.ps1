# Upgrade the local production cuntrubo install from the freshly built exe:
#   ask the running instance to quit (--quit, force stop as fallback) ->
#   backup old exe -> replace -> verify sha256 -> start new version.
# If the proxy was active before the upgrade, the new version is started with
# --start-proxy so the proxy / system proxy / git proxy are restored.
#
# Usage:
#   .\scripts\upgrade.ps1 -InstallDir D:\App\Tools\cuntrubo
#   .\scripts\upgrade.ps1 -InstallDir D:\App\Tools\cuntrubo -DryRun
#   .\scripts\upgrade.ps1 -Exe build\bin\cuntrubo.exe
#
# Install dir resolution order: -InstallDir, $env:CUNTRUBO_INSTALL_DIR,
# running cuntrubo.exe process, uninstall registry entry.
#
# Keep this script ASCII-only for Windows PowerShell 5.1.

param(
    [string]$Exe = '',

    [string]$InstallDir = '',

    [switch]$DryRun,

    [switch]$NoStart,

    [string]$LogPath = ''
)

$ErrorActionPreference = 'Stop'
$script:LogPath = $LogPath
if ($script:LogPath) {
    $logDir = Split-Path -Parent $script:LogPath
    if ($logDir) {
        New-Item -ItemType Directory -Force -Path $logDir | Out-Null
    }
    Set-Content -LiteralPath $script:LogPath -Value '' -Encoding UTF8
}

function Add-LogLine([string]$Line) {
    if ($script:LogPath) {
        try {
            Add-Content -LiteralPath $script:LogPath -Value $Line -Encoding UTF8
        } catch {
            # Logging must never break the upgrade.
        }
    }
}

function Fail([string]$Message) {
    Write-Host "[error] $Message" -ForegroundColor Red
    Add-LogLine "[error] $Message"
    exit 1
}

function Step([string]$Message) {
    Write-Host "[upgrade] $Message"
    Add-LogLine "[upgrade] $Message"
}

$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path

$version = ''
$versionPath = Join-Path $root 'VERSION'
if (Test-Path -LiteralPath $versionPath -PathType Leaf) {
    $version = (Get-Content -LiteralPath $versionPath -Raw -Encoding UTF8).Trim()
}

if (-not $Exe) {
    $Exe = Join-Path $root 'build\bin\cuntrubo.exe'
}
$Exe = [System.IO.Path]::GetFullPath($Exe)
if (-not (Test-Path -LiteralPath $Exe -PathType Leaf)) {
    Fail "built exe not found: $Exe (run 'make build' first)"
}

function Get-TargetProcesses([string]$Path) {
    @(Get-CimInstance Win32_Process -Filter "Name='cuntrubo.exe'" -ErrorAction SilentlyContinue |
        Where-Object {
            $_.ExecutablePath -and
            ([System.IO.Path]::GetFullPath([string]$_.ExecutablePath) -ieq $Path)
        })
}

function Get-InstallDirFromRegistry {
    $bases = @(
        'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall',
        'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall',
        'HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall'
    )
    foreach ($base in $bases) {
        if (-not (Test-Path -LiteralPath $base)) { continue }
        $keys = @(Get-ChildItem -LiteralPath $base -ErrorAction SilentlyContinue)
        foreach ($k in $keys) {
            $p = Get-ItemProperty -LiteralPath $k.PSPath -ErrorAction SilentlyContinue
            if (-not $p) { continue }
            if ($p.DisplayName -and ([string]$p.DisplayName -ieq 'cuntrubo')) {
                if ($p.InstallLocation) {
                    return [string]$p.InstallLocation
                }
                if ($p.UninstallString) {
                    $s = [string]$p.UninstallString
                    if ($s -match '^\s*"([^"]+)"') {
                        return Split-Path -Parent $Matches[1]
                    }
                    $first = ($s -split '\s+')[0]
                    if ($first) {
                        return Split-Path -Parent $first
                    }
                }
            }
        }
    }
    return $null
}

function Resolve-InstallDir([string]$Given) {
    if ($Given) {
        return [System.IO.Path]::GetFullPath($Given)
    }
    if ($env:CUNTRUBO_INSTALL_DIR) {
        return [System.IO.Path]::GetFullPath($env:CUNTRUBO_INSTALL_DIR)
    }
    $procs = @(Get-CimInstance Win32_Process -Filter "Name='cuntrubo.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.ExecutablePath })
    if ($procs.Count -gt 0) {
        return [System.IO.Path]::GetFullPath((Split-Path -Parent ([string]$procs[0].ExecutablePath)))
    }
    $reg = Get-InstallDirFromRegistry
    if ($reg) {
        return [System.IO.Path]::GetFullPath($reg)
    }
    return $null
}

function Get-ListenAddr {
    $dataDir = $env:CUNTRUBO_HOME
    if (-not $dataDir) {
        $dataDir = Join-Path $env:APPDATA 'cuntrubo'
    }
    $settings = Join-Path $dataDir 'settings.json'
    if (Test-Path -LiteralPath $settings -PathType Leaf) {
        try {
            $j = Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json
            if ($j.listen_addr) {
                return [string]$j.listen_addr
            }
        } catch {
            # Fall back to the default listen address.
        }
    }
    return '127.0.0.1:7890'
}

$inetKeyPath = 'Software\Microsoft\Windows\CurrentVersion\Internet Settings'

function Get-SystemProxyState {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($inetKeyPath, $false)
    if (-not $key) {
        return @{ Enabled = 0; Server = '' }
    }
    try {
        return @{
            Enabled = [int]$key.GetValue('ProxyEnable', 0)
            Server  = [string]$key.GetValue('ProxyServer', '')
        }
    } finally {
        $key.Close()
    }
}

function Notify-InetSettingsChanged {
    try {
        Add-Type -Namespace CuntruboUpgrade -Name WinInet -MemberDefinition @'
[DllImport("wininet.dll", SetLastError = true)]
public static extern bool InternetSetOption(IntPtr hInternet, int dwOption, IntPtr lpBuffer, int dwBufferLength);
'@ -ErrorAction SilentlyContinue
        [void][CuntruboUpgrade.WinInet]::InternetSetOption([IntPtr]::Zero, 39, [IntPtr]::Zero, 0)
        [void][CuntruboUpgrade.WinInet]::InternetSetOption([IntPtr]::Zero, 37, [IntPtr]::Zero, 0)
    } catch {
        # Best effort refresh.
    }
}

function Clear-StaleSystemProxy([string]$Addr) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($inetKeyPath, $true)
    if (-not $key) {
        return $false
    }
    $cleared = $false
    try {
        $enabled = [int]$key.GetValue('ProxyEnable', 0)
        $server = [string]$key.GetValue('ProxyServer', '')
        if ($enabled -eq 1 -and $server -ieq $Addr) {
            $key.SetValue('ProxyEnable', 0, [Microsoft.Win32.RegistryValueKind]::DWord)
            $cleared = $true
        }
    } finally {
        $key.Close()
    }
    if ($cleared) {
        Notify-InetSettingsChanged
    }
    return $cleared
}

function Get-GitProxy {
    try {
        $out = & git config --global --get http.proxy 2>$null
        if ($LASTEXITCODE -eq 0 -and $out) {
            return ([string]$out).Trim()
        }
    } catch {
        # git not installed.
    }
    return ''
}

function Clear-StaleGitProxy([string]$Addr) {
    $url = "http://$Addr"
    if ((Get-GitProxy) -ieq $url) {
        try {
            & git config --global --unset http.proxy 2>$null | Out-Null
            & git config --global --unset https.proxy 2>$null | Out-Null
        } catch {
            # Best effort cleanup.
        }
        return $true
    }
    return $false
}

function Start-Target([string]$Path, [string]$Dir, [string[]]$Arguments) {
    $params = @{ FilePath = $Path; WorkingDirectory = $Dir; PassThru = $true }
    if ($Arguments -and $Arguments.Count -gt 0) {
        $params.ArgumentList = $Arguments
    }
    $proc = Start-Process @params
    Start-Sleep -Seconds 3
    if ($proc.HasExited) {
        return $false
    }
    return (@(Get-TargetProcesses $Path).Count -gt 0)
}

$resolvedDir = Resolve-InstallDir $InstallDir
if (-not $resolvedDir) {
    Fail "cannot locate production install dir; pass -InstallDir or set CUNTRUBO_INSTALL_DIR"
}
$installDir = $resolvedDir
$targetExe = Join-Path $installDir 'cuntrubo.exe'
if (-not (Test-Path -LiteralPath $targetExe -PathType Leaf)) {
    Fail "production exe not found: $targetExe"
}
$bak = "$targetExe.bak"

$listenAddr = Get-ListenAddr
$sysState = Get-SystemProxyState
$proxyActive = ($sysState.Enabled -eq 1 -and ($sysState.Server -ieq $listenAddr))
$gitActive = ((Get-GitProxy) -ieq "http://$listenAddr")
$wasRunning = (@(Get-TargetProcesses $targetExe).Count -gt 0)

Step "version     : $version"
Step "source exe  : $Exe"
Step "install dir : $installDir"
Step "target exe  : $targetExe"

if ($DryRun) {
    Step "dry run: would backup $targetExe to $bak"
    if ($wasRunning) {
        Step "dry run: would ask running instance to quit (--quit), force stop as fallback"
    }
    if ($proxyActive -or $gitActive) {
        Step "dry run: proxy was active; would start new exe with --start-proxy"
    } else {
        Step "dry run: proxy was not active; would start new exe without --start-proxy"
    }
    exit 0
}

# 1) Stop the running production instance.
if ($wasRunning) {
    Step "stopping running instance"
    try {
        # --silent keeps old versions (which ignore --quit) from showing a window.
        Start-Process -FilePath $targetExe -ArgumentList '--quit', '--silent' -WindowStyle Hidden | Out-Null
    } catch {
        # Fall back to force stop below.
    }
    $deadline = (Get-Date).AddSeconds(8)
    while ((Get-Date) -lt $deadline) {
        if (@(Get-TargetProcesses $targetExe).Count -eq 0) { break }
        Start-Sleep -Milliseconds 300
    }
    $remaining = @(Get-TargetProcesses $targetExe)
    if ($remaining.Count -gt 0) {
        Step "graceful quit unavailable, forcing stop (pid $($remaining[0].ProcessId))"
        foreach ($p in $remaining) {
            Stop-Process -Id $p.ProcessId -Force -ErrorAction SilentlyContinue
        }
        $deadline = (Get-Date).AddSeconds(5)
        while ((Get-Date) -lt $deadline) {
            if (@(Get-TargetProcesses $targetExe).Count -eq 0) { break }
            Start-Sleep -Milliseconds 300
        }
    }
    if (@(Get-TargetProcesses $targetExe).Count -gt 0) {
        Fail "running instance did not exit: $targetExe"
    }
}

# 2) Clear proxy settings left behind by a force-stopped old version.
#    The new version restores them via --start-proxy when needed.
if (Clear-StaleSystemProxy $listenAddr) {
    Step "cleared stale system proxy ($listenAddr)"
}
if (Clear-StaleGitProxy $listenAddr) {
    Step "cleared stale git proxy (http://$listenAddr)"
}

# 3) Back up the current exe (rolling single copy).
Copy-Item -LiteralPath $targetExe -Destination $bak -Force
Step "backup: $bak"

# 4) Replace the exe, retrying briefly if the file is still locked.
$copied = $false
for ($i = 0; $i -lt 20; $i++) {
    try {
        Copy-Item -LiteralPath $Exe -Destination $targetExe -Force -ErrorAction Stop
        $copied = $true
        break
    } catch {
        Start-Sleep -Milliseconds 500
    }
}
if (-not $copied) {
    Copy-Item -LiteralPath $bak -Destination $targetExe -Force -ErrorAction SilentlyContinue
    Fail "failed to replace $targetExe (file may be locked)"
}

$srcHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $Exe).Hash
$dstHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $targetExe).Hash
if ($srcHash -ne $dstHash) {
    Copy-Item -LiteralPath $bak -Destination $targetExe -Force -ErrorAction SilentlyContinue
    Fail "installed exe does not match the built exe: $targetExe"
}
Step "installed: $targetExe"

if ($NoStart) {
    Step "done (not starting new version)"
    exit 0
}

# 5) Start the new version, restoring the proxy state when it was active.
$startArgs = @()
if ($proxyActive -or $gitActive) {
    $startArgs += '--start-proxy'
    Step "starting new version with --start-proxy"
} else {
    Step "starting new version"
}
if (Start-Target $targetExe $installDir $startArgs) {
    Step "running: $targetExe"
    Step "done"
    exit 0
}

# 6) New version failed to stay running: roll back to the backup.
Step "start failed, rolling back"
Copy-Item -LiteralPath $bak -Destination $targetExe -Force -ErrorAction SilentlyContinue
if (Start-Target $targetExe $installDir @()) {
    Fail "new version failed to start; rolled back to previous version"
}
Fail "new version failed to start and rollback failed; backup is at $bak"
