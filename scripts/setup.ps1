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
#      If there is none, it offers to install one on another computer (e.g. a Raspberry Pi) over SSH: it asks
#      for the address, the port and an optional name, and runs the server installer there (-InstallServer
#      skips the search).
#   2. downloads claudeoff.exe from that server into %LOCALAPPDATA%\claudeoff\bin and adds it to the user PATH
#   3. registers this machine on the server (claudeoff enroll) and logs in; the server must allow it:
#      press "Add a machine" on its dashboard (Machines page) just before: it shows a pairing code and the command with it (-Code); have your
#      authenticator app ready if the server uses two-factor codes. -Token skips this
#      and logs in with a token you created on the server by hand.
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: it is stored only in claudeoff's own config (%APPDATA%\claudeoff).

param(
    [string]$Server = "",
    [string]$Token = "",
    [string]$Name = "",
    [string]$Code = "",
    [switch]$InstallServer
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

# Installs the server on another computer (e.g. a Raspberry Pi) over SSH, running the server installer there in
# one connection: that installer asks for the dashboard user name and password on its own terminal, so this
# script never sees them. It leaves one registration slot open, so this script registers this machine without a code.
function Install-ServerOverSsh {
    if (-not (Get-Command ssh -ErrorAction SilentlyContinue)) {
        Warn "ssh is not available (Settings > Apps > Optional features > OpenSSH Client)."; return $null
    }
    if (-not $InstallServer) {
        $answer = Read-Host "  No claudeoff server found. Install one now on another computer (a Raspberry Pi or any Linux machine you can SSH into)? [y/N]"
        if ($answer -notmatch '^(y|yes)$') { return $null }
    }
    $target = (Read-Host "  SSH address of that computer (user@host or just host; the user defaults to root)").Trim()
    if ($target -notmatch '^[A-Za-z0-9._@-]+$') { Warn "That is not a valid SSH address."; return $null }
    if ($target -notmatch '@') { $target = "root@$target" }
    $hostName = $target.Substring($target.IndexOf('@') + 1)
    $port = (Read-Host "  Port for the dashboard [7777]").Trim()
    if (-not $port) { $port = "7777" }
    if ($port -notmatch '^[0-9]+$') { Warn "The port must be a number."; return $null }
    $domain = (Read-Host "  Optional name for the dashboard on port 80, such as coff.lan (Enter = none; needs a DNS entry in your router)").Trim()
    if ($domain -and $domain -notmatch '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$') { Warn "That is not a valid name."; return $null }
    $url = if ($env:CLAUDEOFF_INSTALLER_URL) { $env:CLAUDEOFF_INSTALLER_URL } else { "https://github.com/varadig/claudeoff/releases/latest/download/install-server.sh" }
    $dom = if ($domain) { $domain } else { "no" }
    $rcmd = 'if [ $(id -u) = 0 ]; then S=; else S=sudo; fi; curl -fsSL URL | $S env CLAUDEOFF_PORT=PORT CLAUDEOFF_DOMAIN=DOM CLAUDEOFF_OPEN_ENROLLMENT=1 bash'
    $rcmd = $rcmd.Replace('URL', $url).Replace('PORT', $port).Replace('DOM', $dom)
    Say "Installing the server on $target (you may be asked for the SSH password, then for the dashboard user name and password)"
    & ssh -t $target $rcmd
    if ($LASTEXITCODE -ne 0) { Warn "The installation on $target did not finish."; return $null }
    $found = "http://${hostName}:$port"
    if ($domain -and (Test-Claudeoff "http://$domain")) { $found = "http://$domain" }
    if (-not (Test-Claudeoff $found)) { Warn "The server was installed but does not answer at $found from here (a firewall in between?)."; return $null }
    Ok "server installed: $found"
    return $found
}

Say "Looking for the claudeoff server"
if ($Server) {
    if ($Server -notmatch '://') { $Server = "http://$Server" }
    $Server = $Server.TrimEnd('/')
    if (-not (Test-Claudeoff $Server)) { Fail "No claudeoff server answers at $Server" }
    Ok $Server
} else {
    if (-not $InstallServer) { $Server = Find-Server }
    if (-not $Server) { $Server = Install-ServerOverSsh }
    if (-not $Server) { Fail "No claudeoff server found on this network. Check you are on the home network, pass -Server http://<address>, or run again to install one." }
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
        Write-Host "  Registering this machine (dashboard -> Machines -> Add a machine shows the pairing code)."
        $enrollArgs = @($Server)
        if ($Name) { $enrollArgs += @("--name", $Name) }
        if (-not $Code -and $health.enroll_code_required) { $Code = Read-Host "  Pairing code from the dashboard (Machines page), or the code from your authenticator app" }
        if ($Code) { $enrollArgs += @("--code", $Code.Trim()) }
        & $exe enroll @enrollArgs
        if ($LASTEXITCODE -ne 0) { Fail "Registration failed. Press "Add a machine" on the dashboard and run the script again with its command, or create a token on the server (claudeoffd device add <name>) and pass -Token." }
    }
}

# --- 4. Checks ----------------------------------------------------------------
Say "Environment"
if (Get-Command git -ErrorAction SilentlyContinue) { Ok "git: $((git --version) -replace 'git version ','')" }
else { Warn "git is not on the PATH: projects have to be cloned (https://git-scm.com/download/win)." }
if (Get-Command claude -ErrorAction SilentlyContinue) { Ok "claude: $(claude --version)" }
else { Warn "claude is not on the PATH: install Claude Code, otherwise resume cannot start." }

Say "Finishing up"
& $exe setup

Say "Handoffs you can pick up"
& $exe list
Write-Host ""
Write-Host "Done. To pick up a handoff: open a NEW terminal, go to the project directory and run:" -ForegroundColor Green
Write-Host "    claudeoff resume" -ForegroundColor White
Write-Host "If the project is elsewhere: claudeoff pull <id> --into <dir> --resume"
