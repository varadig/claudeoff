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
#      and asks you to confirm a server it found by scanning
#   2. downloads claudeoff for this machine from that server into ~/.local/bin and puts it on the PATH
#   3. registers this machine on the server (claudeoff enroll) and logs in; the server must allow it:
#      press "Allow one new machine" on its dashboard (Machines page) just before, and have your
#      authenticator app ready if the server uses two-factor codes. --token skips this
#      and logs in with a token you created on the server by hand.
#   4. checks that git and claude are present, and lists the handoffs available to pick up
#
# The token is a secret: it is stored only in claudeoff's own config
# (~/.config/claudeoff/config.toml, or $XDG_CONFIG_HOME/claudeoff).

# Everything is inside main, called on the last line: with `curl | bash` a half-downloaded script runs nothing.
main() {
set -euo pipefail

local token="" server="" machine_name="" code=""
while [ $# -gt 0 ]; do
    case "$1" in
        --token|-t)  token="${2:-}"; shift 2 ;;
        --server)    server="${2:-}"; shift 2 ;;
        --name)      machine_name="${2:-}"; shift 2 ;;
        --code)      code="${2:-}"; shift 2 ;;
        -h|--help)   sed -n '2,20p' "${BASH_SOURCE[0]:-/dev/null}" 2>/dev/null | sed 's/^# \{0,1\}//'; return 0 ;;
        *)           fail "Unknown argument: $1 (usage: [--server <url>] [--token <token>] [--name <machine-name>] [--code <2fa-code>])" ;;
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
    server="$(discover)" || true
    if [ -z "$server" ]; then
        fail "No claudeoff server found on this network. Check you are on the home network, or pass --server http://<address>."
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
        echo "  Registering this machine (the server must allow it: dashboard → Machines → Allow one new machine)."
        local enroll_args=("$server")
        if [ -n "$machine_name" ]; then enroll_args+=(--name "$machine_name"); fi
        # The server asks for a two-factor code when TOTP is set up. Asked here (not by the program), because
        # under `curl | bash` the program's stdin is the script, not the keyboard.
        if [ -z "$code" ] && printf '%s' "$health" | grep -q '"enroll_code_required"[[:space:]]*:[[:space:]]*true'; then
            code="$(ask "  Two-factor code from your authenticator app: ")"
        fi
        code="$(printf '%s' "$code" | tr -d '[:space:]')"
        if [ -n "$code" ]; then enroll_args+=(--code "$code"); fi
        "$exe" enroll "${enroll_args[@]}" || fail "Registration failed. Allow it on the dashboard and run the script again, or create a token on the server (claudeoffd device add <name>) and pass --token."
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
