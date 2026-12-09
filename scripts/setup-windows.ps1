# claudeoff — Windows setup script
#
# Run (PowerShell, NOT as administrator):
#   & ([scriptblock]::Create((irm http://coff.lan/download/setup-windows.ps1))) -Token <token>
# or from the repo:
#   powershell -ExecutionPolicy Bypass -File scripts\setup-windows.ps1 [-Token <token>]
#
# What it does (idempotent, can be run repeatedly):
#   1. checks that coff.lan resolves; if not, offers to add a hosts entry (with administrator approval)
#   2. downloads claudeoff.exe from the Pi into %LOCALAPPDATA%\claudeoff\bin and adds it to the user PATH
#   3. logs in to the server with the token issued for this machine (claudeoff login)
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: the script stores it nowhere else, only in claudeoff's own config (%APPDATA%\claudeoff).

param(
    [string]$Token = "",
    [string]$Server = "http://coff.lan",
    [string]$PiIP = ""   # only needed if the server name does not resolve (a hosts entry is offered)
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"  # Invoke-WebRequest's progress bar slows it down a lot on PS 5.1

function Say($msg)  { Write-Host "==> $msg" -ForegroundColor Cyan }
function Ok($msg)   { Write-Host "  ✓ $msg" -ForegroundColor Green }
function Warn($msg) { Write-Host "  ! $msg" -ForegroundColor Yellow }
# throw, not exit: in one-liner (scriptblock) mode exit would close the whole PowerShell window.
function Fail($msg) { Write-Host "  ✗ $msg" -ForegroundColor Red; throw "claudeoff setup: $msg" }

$hostName = ([Uri]$Server).Host

# --- 1. Name resolution -------------------------------------------------------
Say "Name resolution: $hostName"
$resolved = $null
try { $resolved = [System.Net.Dns]::GetHostAddresses($hostName) | Select-Object -First 1 } catch { }
if ($resolved) {
    Ok "$hostName → $resolved"
} else {
    Warn "$hostName does not resolve (this machine does not use the server's DNS)."
    if (-not $PiIP) { $PiIP = (Read-Host "  IP address of the server on the local network (e.g. 192.168.1.10)").Trim() }
    if ($PiIP -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { Fail "Invalid IP address: $PiIP" }
    $answer = Read-Host "  Add $PiIP $hostName to the hosts file? This asks for administrator approval. [y/N]"
    if ($answer -notmatch '^(y|yes)$') {
        Fail "Without it the server is not reachable. Set up a DNS entry for $hostName, or run the script again."
    }
    $hosts = "$env:WINDIR\System32\drivers\etc\hosts"
    $line = "$PiIP`t$hostName`t# claudeoff"
    # Writing hosts needs administrator rights: only this one line runs elevated.
    $cmd = "Add-Content -LiteralPath '$hosts' -Value '$line' -Encoding ASCII; ipconfig /flushdns | Out-Null"
    Start-Process powershell -Verb RunAs -Wait -ArgumentList @("-NoProfile", "-Command", $cmd)
    try { $resolved = [System.Net.Dns]::GetHostAddresses($hostName) | Select-Object -First 1 } catch { }
    if (-not $resolved) { Fail "$hostName still does not resolve after the hosts entry." }
    Ok "hosts entry added: $hostName → $resolved"
}

try {
    $health = Invoke-RestMethod -Uri "$Server/api/v1/health" -TimeoutSec 10
    Ok "Server reachable (version: $($health.version))"
} catch {
    Fail "The server does not respond ($Server): $($_.Exception.Message)"
}

# --- 2. Install claudeoff.exe -------------------------------------------------
Say "Installing claudeoff.exe"
if ($env:PROCESSOR_ARCHITECTURE -ne "AMD64") {
    Warn "This machine is $($env:PROCESSOR_ARCHITECTURE); the downloadable binary is windows/amd64 (runs under emulation on ARM)."
}
$binDir = Join-Path $env:LOCALAPPDATA "claudeoff\bin"
$exe = Join-Path $binDir "claudeoff.exe"
New-Item -ItemType Directory -Force -Path $binDir | Out-Null
$tmp = "$exe.download"
Invoke-WebRequest -Uri "$Server/download/claudeoff-windows-amd64.exe" -OutFile $tmp -UseBasicParsing
Move-Item -Force -LiteralPath $tmp -Destination $exe
Unblock-File -LiteralPath $exe
Ok "$exe ($(& $exe version))"

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
$parts = @()
if ($userPath) { $parts = $userPath -split ';' | Where-Object { $_ -ne "" } }
if ($parts -notcontains $binDir) {
    [Environment]::SetEnvironmentVariable("Path", (($parts + $binDir) -join ';'), "User")
    Ok "Added to the PATH (takes effect in a new terminal): $binDir"
} else {
    Ok "Already on the PATH."
}
$env:Path = "$env:Path;$binDir"

# The short command: `cloff` does the same as `claudeoff`.
& $exe alias install

# --- 3. Login -----------------------------------------------------------------
Say "Logging in to the server"
$cfg = Join-Path $env:APPDATA "claudeoff\config.toml"
$needLogin = $true
if (-not $Token -and (Test-Path $cfg)) {
    $who = & $exe list --limit 1 2>&1
    if ($LASTEXITCODE -eq 0) {
        Ok "Already logged in (config: $cfg). New token: -Token <token>"
        $needLogin = $false
    } else {
        Warn "The existing config does not work: $who"
    }
}
if ($needLogin) {
    if (-not $Token) {
        Write-Host "  A token for this machine is needed. Get one on the server:"
        Write-Host "    sudo -u claudeoff claudeoffd device add <machine-name> --config /etc/claudeoff/server.toml" -ForegroundColor DarkGray
        $Token = Read-Host "  Token"
    }
    if (-not $Token) { Fail "Cannot log in without a token." }
    & $exe login $Server $Token.Trim()
    if ($LASTEXITCODE -ne 0) { Fail "Login failed." }
}

# --- 4. Checks ----------------------------------------------------------------
Say "Environment"
if (Get-Command git -ErrorAction SilentlyContinue) { Ok "git: $((git --version) -replace 'git version ','')" }
else { Warn "git is not on the PATH: projects have to be cloned (https://git-scm.com/download/win)." }
if (Get-Command claude -ErrorAction SilentlyContinue) { Ok "claude: $(claude --version)" }
else { Warn "claude is not on the PATH: install Claude Code, otherwise resume cannot start." }

Say "Handoffs you can pick up"
& $exe list
Write-Host ""
Write-Host "Done. To pick up a handoff: open a NEW terminal, go to the project directory and run:" -ForegroundColor Green
Write-Host "    claudeoff resume" -ForegroundColor White
Write-Host "If the project is elsewhere: claudeoff pull <id> --into <dir> --resume"
