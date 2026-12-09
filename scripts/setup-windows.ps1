# claudeoff — Windows setup script
#
# Run (PowerShell, NOT as administrator):
#   & ([scriptblock]::Create((irm http://cod.lan/download/setup-windows.ps1))) -Token <token>
# or from the repo:
#   powershell -ExecutionPolicy Bypass -File scripts\setup-windows.ps1 [-Token <token>]
#
# What it does (idempotent, can be run repeatedly):
#   1. checks that cod.lan resolves; if not, offers to add a hosts entry (with administrator approval)
#   2. downloads claudeoff.exe from the Pi into %LOCALAPPDATA%\claudeoff\bin and adds it to the user PATH
#   3. logs in to the server with the token issued for this machine (claudeoff login)
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: the script stores it nowhere else, only in claudeoff's own config (%APPDATA%\claudeoff).

param(
    [string]$Token = "",
    [string]$Server = "http://cod.lan",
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
Say "Névfeloldás: $hostName"
$resolved = $null
try { $resolved = [System.Net.Dns]::GetHostAddresses($hostName) | Select-Object -First 1 } catch { }
if ($resolved) {
    Ok "$hostName → $resolved"
} else {
    Warn "A $hostName nem oldható fel (ez a gép nem a Pi DNS-ét / AdGuardot használja)."
    if (-not $PiIP) { $PiIP = (Read-Host "  A szerver IP-címe a helyi hálózaton (pl. 192.168.1.10)").Trim() }
    if ($PiIP -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { Fail "Érvénytelen IP-cím: $PiIP" }
    $answer = Read-Host "  Felvegyem a hosts fájlba ($PiIP $hostName)? Rendszergazdai jóváhagyást kér. [i/N]"
    if ($answer -notmatch '^(i|igen|y|yes)$') {
        Fail "Enélkül a szerver nem érhető el. Állíts be DNS-bejegyzést a $hostName névre, vagy futtasd újra a scriptet."
    }
    $hosts = "$env:WINDIR\System32\drivers\etc\hosts"
    $line = "$PiIP`t$hostName`t# claudeoff"
    # Writing hosts needs administrator rights: only this one line runs elevated.
    $cmd = "Add-Content -LiteralPath '$hosts' -Value '$line' -Encoding ASCII; ipconfig /flushdns | Out-Null"
    Start-Process powershell -Verb RunAs -Wait -ArgumentList @("-NoProfile", "-Command", $cmd)
    try { $resolved = [System.Net.Dns]::GetHostAddresses($hostName) | Select-Object -First 1 } catch { }
    if (-not $resolved) { Fail "A hosts-bejegyzés után sem oldható fel a $hostName." }
    Ok "hosts-bejegyzés felvéve: $hostName → $resolved"
}

try {
    $health = Invoke-RestMethod -Uri "$Server/api/v1/health" -TimeoutSec 10
    Ok "Szerver elérhető (verzió: $($health.version))"
} catch {
    Fail "A szerver nem válaszol ($Server): $($_.Exception.Message)"
}

# --- 2. Install claudeoff.exe -------------------------------------------------
Say "claudeoff.exe telepítése"
if ($env:PROCESSOR_ARCHITECTURE -ne "AMD64") {
    Warn "Ez a gép $($env:PROCESSOR_ARCHITECTURE); a letölthető bináris windows/amd64 (ARM-on emulációval fut)."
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
    Ok "A PATH-hoz adva (új terminálban lesz érvényes): $binDir"
} else {
    Ok "Már a PATH-on van."
}
$env:Path = "$env:Path;$binDir"

# --- 3. Login -----------------------------------------------------------------
Say "Belépés a szerverre"
$cfg = Join-Path $env:APPDATA "claudeoff\config.toml"
$needLogin = $true
if (-not $Token -and (Test-Path $cfg)) {
    $who = & $exe list --limit 1 2>&1
    if ($LASTEXITCODE -eq 0) {
        Ok "Már be vagy lépve (konfig: $cfg). Új token: -Token <token>"
        $needLogin = $false
    } else {
        Warn "A meglévő konfig nem működik: $who"
    }
}
if ($needLogin) {
    if (-not $Token) {
        Write-Host "  A géphez tartozó token kell. A Pi-n így kapsz egyet:"
        Write-Host "    sudo -u claudeoff claudeoffd device add <gépnév> --config /etc/claudeoff/server.toml" -ForegroundColor DarkGray
        $Token = Read-Host "  Token"
    }
    if (-not $Token) { Fail "Token nélkül nem lehet belépni." }
    & $exe login $Server $Token.Trim()
    if ($LASTEXITCODE -ne 0) { Fail "A belépés nem sikerült." }
}

# --- 4. Checks ----------------------------------------------------------------
Say "Környezet"
if (Get-Command git -ErrorAction SilentlyContinue) { Ok "git: $((git --version) -replace 'git version ','')" }
else { Warn "Nincs git a PATH-on: a projekteket klónozni kell (https://git-scm.com/download/win)." }
if (Get-Command claude -ErrorAction SilentlyContinue) { Ok "claude: $(claude --version)" }
else { Warn "Nincs claude a PATH-on: telepítsd a Claude Code-ot, különben a resume nem indul el." }

Say "Átvehető munkák"
& $exe list
Write-Host ""
Write-Host "Kész. Egy munka átvétele: nyiss ÚJ terminált, lépj a projekt mappájába, és futtasd:" -ForegroundColor Green
Write-Host "    claudeoff resume" -ForegroundColor White
Write-Host "Ha a projekt máshol van: claudeoff pull <id> --into <mappa> --resume"
