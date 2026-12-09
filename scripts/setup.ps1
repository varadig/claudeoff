# claudeoff — Windows setup script
#
# Run (PowerShell, NOT as administrator):
#   & ([scriptblock]::Create((irm http://cloff.lan/download/setup.ps1)))
# or from the repo:
#   powershell -ExecutionPolicy Bypass -File scripts\setup.ps1 [-Server http://cloff.lan] [-Token <token>] [-Name <machine-name>] [-Code <2fa-code>]
#
# What it does (idempotent, can be run repeatedly):
#   1. finds the claudeoff server on the local network (-Server, well-known names, then a subnet scan)
#      and asks you to confirm a server it found by scanning
#   2. downloads claudeoff.exe from that server into %LOCALAPPDATA%\claudeoff\bin and adds it to the user PATH
#   3. registers this machine on the server (claudeoff enroll) and logs in; the server must allow it:
#      press "Allow one new machine" on its dashboard (Machines page) just before, and have your
#      authenticator app ready if the server uses two-factor codes. -Token skips this
#      and logs in with a token you created on the server by hand.
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: it is stored only in claudeoff's own config (%APPDATA%\claudeoff).

param(
    [string]$Server = "",
    [string]$Token = "",
    [string]$Name = "",
    [string]$Code = ""
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"  # Invoke-WebRequest's progress bar slows it down a lot on PS 5.1

function Say($msg)  { Write-Host "==> $msg" -ForegroundColor Cyan }
function Ok($msg)   { Write-Host "  ✓ $msg" -ForegroundColor Green }
function Warn($msg) { Write-Host "  ! $msg" -ForegroundColor Yellow }
# throw, not exit: in one-liner (scriptblock) mode exit would close the whole PowerShell window.
function Fail($msg) { Write-Host "  ✗ $msg" -ForegroundColor Red; throw "claudeoff setup: $msg" }

# --- 1. Find the server -------------------------------------------------------
function Test-Claudeoff($url) {
    try {
        $h = Invoke-RestMethod -Uri "$url/api/v1/health" -TimeoutSec 3
        return ($h.service -eq "claudeoff")
    } catch { return $false }
}

# Well-known names first; then a scan of the local /24 for the server's port (7777) and port 80
# (reverse proxy). A server found by scanning is confirmed by the user, because the script goes on to
# download and run a program from it.
function Find-Server {
    foreach ($cand in @("http://cloff.lan", "http://coff.lan", "http://cloff.local")) {
        if (Test-Claudeoff $cand) { Ok "found by name: $cand"; return $cand }
    }
    Warn "No well-known name answers; scanning the local network (about 5 seconds)..."
    $cfg = Get-NetIPConfiguration | Where-Object { $_.IPv4DefaultGateway -and $_.NetAdapter.Status -eq "Up" } | Select-Object -First 1
    $ip = $null
    if ($cfg) { $ip = $cfg.IPv4Address.IPAddress | Select-Object -First 1 }
    if (-not $ip) { Warn "Cannot tell this machine's network address."; return $null }
    $prefix = $ip.Substring(0, $ip.LastIndexOf("."))
    $pending = foreach ($i in 1..254) { foreach ($port in 7777, 80) {
        $c = New-Object System.Net.Sockets.TcpClient
        [pscustomobject]@{ Client = $c; Host = "$prefix.$i"; Port = $port; Task = $c.ConnectAsync("$prefix.$i", $port) }
    } }
    Start-Sleep -Milliseconds 1500
    $found = @()
    foreach ($p in $pending) {
        if ($p.Task.IsCompleted -and -not $p.Task.IsFaulted -and -not $p.Task.IsCanceled) {
            $url = if ($p.Port -eq 80) { "http://$($p.Host)" } else { "http://$($p.Host):$($p.Port)" }
            if (Test-Claudeoff $url) { $found += $url }
        }
        $p.Client.Close()
    }
    if (-not $found) { return $null }
    if ($found.Count -gt 1) { Warn "More than one claudeoff server answered: $($found -join ' ')" }
    $answer = Read-Host "  Found a claudeoff server at $($found[0]). This script will download and run a program from it. Use it? [Y/n]"
    if ($answer -match '^(n|no)$') { Warn "Not confirmed. Pass -Server <address> to choose one yourself."; return $null }
    return $found[0]
}

Say "Looking for the claudeoff server"
if ($Server) {
    if ($Server -notmatch '://') { $Server = "http://$Server" }
    $Server = $Server.TrimEnd('/')
    if (-not (Test-Claudeoff $Server)) { Fail "No claudeoff server answers at $Server" }
    Ok $Server
} else {
    $Server = Find-Server
    if (-not $Server) { Fail "No claudeoff server found on this network. Check you are on the home network, or pass -Server http://<address>." }
}
try {
    $health = Invoke-RestMethod -Uri "$Server/api/v1/health" -TimeoutSec 10
    Ok "Server: $Server (version: $($health.version))"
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
    if ($Token) {
        & $exe login $Server $Token.Trim()
        if ($LASTEXITCODE -ne 0) { Fail "Login failed." }
    } else {
        Write-Host "  Registering this machine (the server must allow it: dashboard -> Machines -> Allow one new machine)."
        $enrollArgs = @($Server)
        if ($Name) { $enrollArgs += @("--name", $Name) }
        if (-not $Code -and $health.enroll_code_required) { $Code = Read-Host "  Two-factor code from your authenticator app" }
        if ($Code) { $enrollArgs += @("--code", $Code.Trim()) }
        & $exe enroll @enrollArgs
        if ($LASTEXITCODE -ne 0) { Fail "Registration failed. Allow it on the dashboard and run the script again, or create a token on the server (claudeoffd device add <name>) and pass -Token." }
    }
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
