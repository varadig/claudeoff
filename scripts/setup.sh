#!/usr/bin/env bash
# claudeoff — setup script for macOS and Linux
#
# Run (Terminal, NOT with sudo):
#   curl -fsSL http://cloff.lan/download/setup.sh | bash
# or from the repo:
#   bash scripts/setup.sh [--server http://cloff.lan] [--token <token>] [--name <machine-name>]
#
# What it does (idempotent, can be run repeatedly):
#   1. finds the claudeoff server on the local network (--server, well-known names, then a subnet scan)
#      and asks you to confirm a server it found by scanning. If there is none, it offers to install one
#      on another computer (e.g. a Raspberry Pi) over SSH: it asks for the address, the port and an
#      optional name, and runs the server installer there (--install-server skips the search)
#   2. downloads claudeoff for this machine from that server into ~/.local/bin and puts it on the PATH
#   3. registers this machine on the server (claudeoff enroll) and logs in; the server must allow it:
#      press "Add a machine" on its dashboard (Machines page) just before: it shows a pairing code and
#      this script's command with the code already in it (--code). --token skips this
#      and logs in with a token you created on the server by hand.
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: it is stored only in claudeoff's own config
# (~/.config/claudeoff/config.toml, or $XDG_CONFIG_HOME/claudeoff).

# Everything is inside main, called on the last line: with `curl | bash` a half-downloaded script runs nothing.
main() {
set -euo pipefail

local token="" server="" machine_name="" code="" install_server=0
while [ $# -gt 0 ]; do
    case "$1" in
        --token|-t)  token="${2:-}"; shift 2 ;;
        --server)    server="${2:-}"; shift 2 ;;
        --name)      machine_name="${2:-}"; shift 2 ;;
        --code)      code="${2:-}"; shift 2 ;;
        --install-server) install_server=1; shift ;;
        -h|--help)   sed -n '2,20p' "${BASH_SOURCE[0]:-/dev/null}" 2>/dev/null | sed 's/^# \{0,1\}//'; return 0 ;;
        *)           fail "Unknown argument: $1 (usage: [--server <url>] [--token <token>] [--name <machine-name>] [--code <pairing-code>] [--install-server])" ;;
    esac
done

local os
case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux)  os=linux ;;
    *)      fail "This script is for macOS and Linux (this machine: $(uname -s)). On Windows use setup.ps1." ;;
esac
if [ "$(id -u)" -eq 0 ]; then fail "Do not run it with sudo: it installs for your own user."; fi

# --- 1. Find the server -------------------------------------------------------
say "Looking for the claudeoff server"
if [ -n "$server" ]; then
    case "$server" in *://*) ;; *) server="http://$server" ;; esac
    server="${server%/}"
    if ! is_claudeoff "$server"; then fail "No claudeoff server answers at $server"; fi
    ok "$server"
else
    if [ "$install_server" -eq 0 ]; then server="$(discover)" || true; fi
    if [ -z "$server" ]; then
        # No server yet: offer to install one on another computer over SSH (sets $server). Not run inside
        # $(...), because ssh needs the terminal for its password prompts.
        offer_server_install || fail "No claudeoff server found on this network. Check you are on the home network, pass --server http://<address>, or run again to install one."
    fi
fi
local health
health="$(curl -fsS --max-time 10 "$server/api/v1/health" 2>&1)" || fail "The server does not respond ($server): $health"
ok "Server: $server (version: $(printf '%s' "$health" | sed -nE 's/.*"version"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p'))"

# --- 2. Install claudeoff -----------------------------------------------------
say "Installing claudeoff"
local arch
case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64)  arch=amd64
            # A Terminal running under Rosetta reports x86_64 on Apple silicon too: the native binary is better there.
            if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = "1" ]; then arch=arm64; fi ;;
    *)      fail "Unknown processor: $(uname -m)" ;;
esac
local bin_dir="$HOME/.local/bin"
local exe="$bin_dir/claudeoff"
mkdir -p "$bin_dir"
local tmp="$exe.download"
if ! curl -fsSL --max-time 300 -o "$tmp" "$server/download/claudeoff-$os-$arch"; then
    rm -f "$tmp"
    fail "Download failed: $server/download/claudeoff-$os-$arch"
fi
chmod 0755 "$tmp"
if [ "$os" = darwin ]; then xattr -d com.apple.quarantine "$tmp" 2>/dev/null || true; fi
# mv gives a new inode: overwriting a signed binary in place can get it killed on Apple silicon.
mv -f "$tmp" "$exe"
ok "$exe ($("$exe" version))"

case ":$PATH:" in
    *":$bin_dir:"*) ok "Already on the PATH." ;;
    *)
        local rc
        case "${SHELL:-/bin/zsh}" in
            */bash) rc="$HOME/.bash_profile" ;;
            *)      rc="$HOME/.zshrc" ;;
        esac
        if [ -f "$rc" ] && grep -q '# claudeoff PATH' "$rc"; then
            ok "PATH line already in $rc (takes effect in a new terminal)."
        else
            printf '\nexport PATH="$HOME/.local/bin:$PATH"  # claudeoff PATH\n' >> "$rc"
            ok "Added to the PATH in $rc (takes effect in a new terminal): $bin_dir"
        fi
        ;;
esac
export PATH="$PATH:$bin_dir"

# The short command: `cloff` does the same as `claudeoff`.
"$exe" alias install

# --- 3. Login -----------------------------------------------------------------
say "Logging in to the server"
local cfg="${CLAUDEOFF_CONFIG:-${XDG_CONFIG_HOME:-$HOME/.config}/claudeoff/config.toml}"
local need_login=1
if [ -z "$token" ] && [ -f "$cfg" ]; then
    local who
    if who="$("$exe" list --limit 1 2>&1)"; then
        ok "Already logged in (config: $cfg). New token: --token <token>"
        need_login=0
    else
        warn "The existing config does not work: $who"
    fi
fi
if [ "$need_login" -eq 1 ]; then
    if [ -n "$token" ]; then
        token="$(printf '%s' "$token" | tr -d '[:space:]')"
        "$exe" login "$server" "$token" || fail "Login failed."
    else
        echo "  Registering this machine (dashboard → Machines → Add a machine shows the pairing code)."
        local enroll_args=("$server")
        if [ -n "$machine_name" ]; then enroll_args+=(--name "$machine_name"); fi
        # The server asks for a two-factor code when TOTP is set up. Asked here (not by the program), because
        # under `curl | bash` the program's stdin is the script, not the keyboard.
        if [ -z "$code" ] && printf '%s' "$health" | grep -q '"enroll_code_required"[[:space:]]*:[[:space:]]*true'; then
            code="$(ask "  Pairing code from the dashboard (Machines page), or the code from your authenticator app: ")"
        fi
        code="$(printf '%s' "$code" | tr -d '[:space:]')"
        if [ -n "$code" ]; then enroll_args+=(--code "$code"); fi
        "$exe" enroll "${enroll_args[@]}" || fail "Registration failed. Press "Add a machine" on the dashboard and run the script again with its command, or create a token on the server (claudeoffd device add <name>) and pass --token."
    fi
fi

# --- 4. Checks ----------------------------------------------------------------
say "Environment"
# /usr/bin/git exists even without the Command Line Tools (it is a stub that opens an installer), so run it.
local gitv
if gitv="$(git --version 2>/dev/null)"; then ok "git: ${gitv#git version }"
else warn "git is not usable: install the Command Line Tools (xcode-select --install), otherwise projects cannot be cloned."; fi
if command -v claude >/dev/null 2>&1; then ok "claude: $(claude --version 2>/dev/null || echo '?')"
else warn "claude is not on the PATH: install Claude Code, otherwise resume cannot start."; fi

say "Finishing up"
# Offers the automatic push hook; the questions go to the terminal because stdin is the script under `curl | bash`.
if [ -r /dev/tty ]; then "$exe" setup < /dev/tty || true; else "$exe" setup || true; fi

say "Handoffs you can pick up"
"$exe" list || true
echo
printf '\033[32mDone. To pick up a handoff: open a NEW terminal, go to the project directory and run:\033[0m\n'
printf '    claudeoff resume\n'
echo "If the project is elsewhere: claudeoff pull <id> --into <dir> --resume"
}

say()  { printf '\033[36m==> %s\033[0m\n' "$1"; }
ok()   { printf '\033[32m  ✓ %s\033[0m\n' "$1"; }
warn() { printf '\033[33m  ! %s\033[0m\n' "$1"; }
fail() { printf '\033[31m  ✗ %s\033[0m\n' "$1" >&2; exit 1; }

# Installs the server on another computer (e.g. a Raspberry Pi) over SSH, running the server installer there
# in one connection: the installer asks for the dashboard user name and password on that terminal, so this
# script never sees them. It sets $server (a variable of main) and leaves one registration slot open, so
# the rest of this script registers this machine without a code.
offer_server_install() {
    [ -r /dev/tty ] || return 1
    command -v ssh >/dev/null 2>&1 || { warn "ssh is not available on this machine."; return 1; }
    local answer target host port domain url rcmd
    if [ "$install_server" -eq 0 ]; then
        answer="$(ask "  No claudeoff server found. Install one now on another computer (a Raspberry Pi or any Linux machine you can SSH into)? [y/N] ")"
        printf '%s' "$answer" | grep -Eiq '^(y|yes)$' || return 1
    fi
    target="$(ask "  SSH address of that computer (user@host or just host; the user defaults to root): ")"
    target="$(printf '%s' "$target" | tr -d '[:space:]')"
    printf '%s' "$target" | grep -Eq '^[A-Za-z0-9._@-]+$' || { warn "That is not a valid SSH address."; return 1; }
    case "$target" in *@*) ;; *) target="root@$target" ;; esac
    host="${target#*@}"
    port="$(ask "  Port for the dashboard [7777]: ")"
    port="$(printf '%s' "${port:-7777}" | tr -d '[:space:]')"
    case "$port" in ''|*[!0-9]*) warn "The port must be a number."; return 1 ;; esac
    domain="$(ask "  Optional name for the dashboard on port 80, such as coff.lan (Enter = none; needs a DNS entry in your router): ")"
    domain="$(printf '%s' "$domain" | tr -d '[:space:]')"
    if [ -n "$domain" ]; then
        printf '%s' "$domain" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$' || { warn "That is not a valid name."; return 1; }
    fi
    url="${CLAUDEOFF_INSTALLER_URL:-https://github.com/varadig/claudeoff/releases/latest/download/install-server.sh}"
    rcmd="if [ \$(id -u) = 0 ]; then S=; else S=sudo; fi; curl -fsSL $url | \$S env CLAUDEOFF_PORT=$port CLAUDEOFF_DOMAIN=${domain:-no} CLAUDEOFF_OPEN_ENROLLMENT=1 bash"
    say "Installing the server on $target (you may be asked for the SSH password, then for the dashboard user name and password)"
    ssh -t "$target" "$rcmd" || { warn "The installation on $target did not finish."; return 1; }
    server="http://$host:$port"
    if [ -n "$domain" ] && is_claudeoff "http://$domain"; then server="http://$domain"; fi
    is_claudeoff "$server" || { warn "The server was installed but does not answer at $server from here (a firewall in between?)."; return 1; }
    ok "server installed: $server"
}

# Under `curl | bash` stdin is the script itself, so questions are read from the terminal.
ask() {
    local reply=""
    if [ -r /dev/tty ]; then
        printf '%s' "$1" > /dev/tty
        IFS= read -r reply < /dev/tty || true
    fi
    printf '%s' "$reply"
}

# True if the URL answers like a claudeoff server (the health endpoint names the service).
is_claudeoff() {
    curl -fsS --connect-timeout 1 --max-time 3 "$1/api/v1/health" 2>/dev/null | grep -q '"service"[[:space:]]*:[[:space:]]*"claudeoff"'
}

# Prints the server URL. Well-known names first; then a scan of the local /24 for the server's port
# (7777) and port 80 (reverse proxy). A server found by scanning is confirmed by the user, because the
# script goes on to download and run a program from it.
discover() {
    local cand
    for cand in http://cloff.lan http://coff.lan http://cloff.local; do
        if is_claudeoff "$cand"; then ok "found by name: $cand" >&2; printf '%s' "$cand"; return 0; fi
    done
    warn "No well-known name answers; scanning the local network (about 5 seconds)…" >&2
    local ip prefix
    ip="$(local_ip)"
    if [ -z "$ip" ]; then warn "Cannot tell this machine's network address." >&2; return 1; fi
    prefix="${ip%.*}"
    local found
    # The host is passed as an argument (BSD xargs -I refuses long command templates).
    found="$(seq 1 254 | xargs -P 64 -n 1 sh -c '
        host="$0.$1"
        for port in 7777 80; do
            if curl -fsS --connect-timeout 1 --max-time 3 "http://$host:$port/api/v1/health" 2>/dev/null \
                | grep -q "\"service\"[[:space:]]*:[[:space:]]*\"claudeoff\""; then
                if [ $port = 80 ]; then echo "http://$host"; else echo "http://$host:$port"; fi
                break
            fi
        done' "$prefix" 2>/dev/null | head -n 5)"
    if [ -z "$found" ]; then return 1; fi
    local first
    first="$(printf '%s\n' "$found" | head -n 1)"
    if [ "$(printf '%s\n' "$found" | wc -l | tr -d ' ')" -gt 1 ]; then
        warn "More than one claudeoff server answered: $(printf '%s' "$found" | tr '\n' ' ')" >&2
    fi
    # No terminal to ask on (e.g. run from automation): never trust a scanned server silently.
    if [ ! -r /dev/tty ]; then warn "Found $first, but cannot ask for confirmation. Pass --server $first." >&2; return 1; fi
    local answer
    answer="$(ask "  Found a claudeoff server at $first. This script will download and run a program from it. Use it? [Y/n] ")"
    if printf '%s' "$answer" | grep -Eiq '^(n|no)$'; then
        warn "Not confirmed. Pass --server <address> to choose one yourself." >&2
        return 1
    fi
    printf '%s' "$first"
}

# This machine's IPv4 address on the interface that holds the default route.
local_ip() {
    if [ "$(uname -s)" = "Darwin" ]; then
        local iface
        iface="$(route -n get default 2>/dev/null | awk '/interface:/ { print $2; exit }')"
        [ -n "$iface" ] && ipconfig getifaddr "$iface" 2>/dev/null
    else
        ip -4 route get 1.1.1.1 2>/dev/null | sed -nE 's/.* src ([0-9.]+).*/\1/p' | head -n 1
    fi
}

main "$@"
