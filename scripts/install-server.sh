#!/usr/bin/env bash
# claudeoff — install or update the server on a Linux box (Raspberry/Banana Pi, any systemd machine).
#
# Run on the server itself:
#   curl -fsSL https://github.com/varadig/claudeoff/releases/latest/download/install-server.sh | sudo bash
#
# What it does (idempotent: running it again updates the program and keeps your data and settings):
#   1. downloads claudeoffd for this machine from the GitHub release and checks its SHA256
#   2. creates the claudeoff user, the data directory, the systemd service and /etc/claudeoff/server.toml
#      (an existing server.toml is never overwritten)
#   3. optionally names the machine "coff" and installs avahi, so every computer on the network can
#      reach it as coff.local without any DNS setup
#   4. starts the service and asks for the dashboard user name and password (typed here, on the server)
#
# This script is the only moment the server talks to the internet (to GitHub, to fetch the release).
# The running server never makes an outgoing connection.
#
# Options (environment): CLAUDEOFF_VERSION=v0.2.0 (default: latest), CLAUDEOFF_DATA_DIR=/mnt/disk/claudeoff
# (default /var/lib/claudeoff), CLAUDEOFF_HOSTNAME=coff (name the machine without asking; "no" = never ask),
# CLAUDEOFF_ADMIN_USER / CLAUDEOFF_ADMIN_PASSWORD (dashboard login without asking, for unattended installs),
# CLAUDEOFF_PORT=7777 (the port the dashboard and API listen on; opened in ufw for the local network),
# CLAUDEOFF_DOMAIN=coff.lan (also serve it on port 80 under this name through Caddy; "no" = never ask),
# CLAUDEOFF_OPEN_ENROLLMENT=1 (let one machine register itself right after the install: used by the setup scripts).
#
# The setup scripts (setup.sh / setup.ps1) can run this installer for you over SSH, from the computer you
# are sitting at: they ask for the server's address, the port and an optional name and pass them on.

# Everything is inside main, called on the last line: with `curl | bash` a half-downloaded script runs nothing.
main() {
set -euo pipefail

local repo="varadig/claudeoff"
local version="${CLAUDEOFF_VERSION:-latest}"
local data_dir="${CLAUDEOFF_DATA_DIR:-/var/lib/claudeoff}"
local port="${CLAUDEOFF_PORT:-}"

[ "$(uname -s)" = "Linux" ] || fail "This installer is for Linux servers (this machine: $(uname -s))."
[ "$(id -u)" -eq 0 ] || fail "Run it as root: curl -fsSL <link> | sudo bash"
command -v systemctl >/dev/null 2>&1 || fail "systemd is required (systemctl was not found)."
command -v curl >/dev/null 2>&1 || fail "curl is required."
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required."
case "$data_dir" in /*) ;; *) fail "CLAUDEOFF_DATA_DIR must be an absolute path." ;; esac
if [ -n "$port" ]; then
    case "$port" in ''|*[!0-9]*) fail "CLAUDEOFF_PORT must be a number." ;; esac
    { [ "$port" -ge 1 ] && [ "$port" -le 65535 ]; } || fail "CLAUDEOFF_PORT must be between 1 and 65535."
fi

local arch
case "$(uname -m)" in
    aarch64|arm64)  arch=arm64 ;;
    armv7l|armv6l)  arch=armv7 ;;
    x86_64|amd64)   arch=amd64 ;;
    *) fail "Unknown processor: $(uname -m)" ;;
esac

local base
if [ "$version" = "latest" ]; then base="https://github.com/$repo/releases/latest/download"
else base="https://github.com/$repo/releases/download/$version"; fi

local tmp
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"

say "Downloading claudeoff ($version) for linux/$arch"
fetch SHA256SUMS
local files=("claudeoffd-linux-$arch" claudeoffd.service server.toml setup.sh setup.ps1
    claudeoff-darwin-arm64 claudeoff-darwin-amd64 claudeoff-linux-amd64 claudeoff-linux-arm64 claudeoff-windows-amd64.exe)
local f
for f in "${files[@]}"; do fetch "$f"; done
say "Checking the checksums"
grep -F -f <(printf '%s\n' "${files[@]}") SHA256SUMS | sha256sum -c --quiet - || fail "A downloaded file does not match SHA256SUMS. Nothing was installed."
[ "$(grep -c -F -f <(printf '%s\n' "${files[@]}") SHA256SUMS)" -ge "${#files[@]}" ] || fail "SHA256SUMS does not list every file. Nothing was installed."
ok "all files verified"

say "Installing"
id claudeoff >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin claudeoff
install -d -o claudeoff -g claudeoff -m 0700 "$data_dir"
install -d -m 0755 /etc/claudeoff
if [ ! -f /etc/claudeoff/server.toml ]; then
    sed "s|^data_dir = .*|data_dir = \"$data_dir\"|" server.toml > /etc/claudeoff/server.toml
    chmod 0644 /etc/claudeoff/server.toml
elif [ -n "${CLAUDEOFF_DATA_DIR:-}" ]; then
    # The service's write access follows CLAUDEOFF_DATA_DIR (drop-in below), so the existing config must too.
    sed -i "s|^data_dir = .*|data_dir = \"$data_dir\"|" /etc/claudeoff/server.toml
fi
if [ -n "$port" ]; then
    sed -i "s|^listen = .*|listen = \":$port\"|" /etc/claudeoff/server.toml
fi
port="$(sed -nE 's/^listen *= *"[^"]*:([0-9]+)".*/\1/p' /etc/claudeoff/server.toml | head -n 1)"
port="${port:-7777}"
data_dir="$(sed -nE 's/^data_dir *= *"([^"]*)".*/\1/p' /etc/claudeoff/server.toml | head -n 1)"
data_dir="${data_dir:-/var/lib/claudeoff}"
install -d -o claudeoff -g claudeoff -m 0700 "$data_dir"
install -m 0755 "claudeoffd-linux-$arch" /usr/local/bin/claudeoffd
install -m 0644 claudeoffd.service /etc/systemd/system/claudeoffd.service
local dropin=/etc/systemd/system/claudeoffd.service.d/data-dir.conf
if [ "$data_dir" != /var/lib/claudeoff ]; then
    install -d -m 0755 "$(dirname "$dropin")"
    # The empty ReadWritePaths= resets the list inherited from the main unit.
    printf '[Unit]\nRequiresMountsFor=%s\n\n[Service]\nReadWritePaths=\nReadWritePaths=%s\n' "$data_dir" "$data_dir" > "$dropin"
else
    rm -f "$dropin"
fi
install -d -o claudeoff -g claudeoff -m 0755 "$data_dir/downloads"
rm -f "$data_dir/downloads/setup-windows.ps1" "$data_dir/downloads/setup-macos.sh"
for f in setup.sh setup.ps1 claudeoff-darwin-arm64 claudeoff-darwin-amd64 claudeoff-linux-amd64 claudeoff-linux-arm64 claudeoff-windows-amd64.exe; do
    install -o claudeoff -g claudeoff -m 0644 "$f" "$data_dir/downloads/$f"
done
ok "claudeoffd installed (data: $data_dir)"

name_the_machine
open_firewall "$port"
setup_domain "$port"
systemctl daemon-reload
systemctl enable --quiet claudeoffd
systemctl restart claudeoffd
local i
for i in $(seq 1 40); do
    if curl -fsS --max-time 3 http://127.0.0.1:$port/api/v1/health >/dev/null 2>&1; then break; fi
    sleep 1
done
curl -fsS --max-time 5 http://127.0.0.1:$port/api/v1/health >/dev/null 2>&1 || {
    journalctl -u claudeoffd -n 20 --no-pager >&2 || true
    fail "The service did not start. The log above shows why (or: journalctl -u claudeoffd)."
}
ok "claudeoffd is running ($(/usr/local/bin/claudeoffd version))"

if [ "${CLAUDEOFF_OPEN_ENROLLMENT:-}" = 1 ]; then
    claudeoffd_as_service enroll open >/dev/null 2>&1 && ok "one machine may register itself in the next 10 minutes"
fi
local url ip host
ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
host="$(hostname)"
url="$(claudeoffd_as_service dashboard setup-url 2>/dev/null | grep '^http' || true)"
echo
if [ -z "$url" ]; then
    ok "the dashboard login already exists (user and password are kept)"
    printf '\033[32mDone. The dashboard: http://%s:%s\033[0m\n' "${ip:-$host}" "$port"
elif set_admin_login; then
    printf '\033[32mDone. Log in to the dashboard with that user name and password:\033[0m\n\n    http://%s:%s\n' "${ip:-$host}" "$port"
else
    # No terminal to ask on, or the questions were skipped: the one-time link lets you choose it in the browser.
    printf '\033[32mDone. Open this link in your browser to choose the dashboard user name and password:\033[0m\n\n    %s\n' "${url/\/\/$host/\/\/${ip:-$host}}"
fi
if avahi_running; then printf '    (also reachable as http://%s.local:%s)\n' "$host" "$port"; fi
if [ -n "${DOMAIN_OK:-}" ]; then
    printf '    (and as http://%s once that name points to %s: add a DNS entry for it in your router or Pi-hole/AdGuard, or a hosts-file line on each computer)\n' "$DOMAIN_OK" "${ip:-this server}"
fi
echo
echo "To add a computer afterwards: open the dashboard, Machines page, and follow \"Add a machine\"."
}

# Opens a TCP port for the local /24 if ufw is active (a default-deny firewall would otherwise hide the server).
open_firewall() {
    local port="$1" ip subnet
    command -v ufw >/dev/null 2>&1 || return 0
    ufw status 2>/dev/null | grep -q '^Status: active' || return 0
    ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
    case "$ip" in *.*.*.*) subnet="${ip%.*}.0/24" ;; *) return 0 ;; esac
    if ufw allow from "$subnet" to any port "$port" proto tcp comment claudeoff >/dev/null 2>&1; then
        ok "firewall: port $port is open for $subnet"
    else
        warn "Could not open port $port in ufw: ufw allow from $subnet to any port $port proto tcp"
    fi
}

# Optionally serves the dashboard on port 80 under a name (e.g. coff.lan) through Caddy, limited to the local
# network. The existing Caddyfile only gets one `import` line (after a backup); if Caddy rejects the result the
# change is undone, so other sites on this machine are never left broken.
setup_domain() {
    local port="$1" domain="${CLAUDEOFF_DOMAIN:-}"
    [ "$domain" = "no" ] && return 0
    if [ -z "$domain" ]; then
        [ -r /dev/tty ] || return 0
        domain="$(ask "Also serve it on port 80 under a name such as coff.lan (installs Caddy; needs a DNS entry in your router)? Name, or Enter to skip: ")"
        [ -n "$domain" ] || return 0
    fi
    printf '%s' "$domain" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$' || { warn "\"$domain\" is not a valid name; skipped."; return 0; }
    if ! command -v caddy >/dev/null 2>&1; then
        if command -v apt-get >/dev/null 2>&1; then
            DEBIAN_FRONTEND=noninteractive apt-get install -y -qq caddy >/dev/null 2>&1 || { warn "Could not install Caddy; the name was skipped."; return 0; }
        else
            warn "Caddy is not installed and there is no apt: install it, then run this installer again."
            return 0
        fi
    fi
    local cf=/etc/caddy/Caddyfile snippet=/etc/caddy/claudeoff.caddy bak=""
    install -d -m 0755 /etc/caddy
    if [ -f "$cf" ]; then bak="$cf.claudeoff-bak-$(date +%Y%m%d%H%M%S)"; cp -a "$cf" "$bak"; else : > "$cf"; fi
    printf 'http://%s {\n\t@outside not remote_ip private_ranges\n\trespond @outside 403\n\treverse_proxy 127.0.0.1:%s\n}\n' "$domain" "$port" > "$snippet"
    grep -qF "import $snippet" "$cf" || printf '\nimport %s\n' "$snippet" >> "$cf"
    if caddy validate --config "$cf" --adapter caddyfile >/dev/null 2>&1; then
        systemctl enable --now caddy >/dev/null 2>&1 || true
        systemctl reload caddy >/dev/null 2>&1 || systemctl restart caddy >/dev/null 2>&1 || true
        open_firewall 80
        DOMAIN_OK="$domain"
        ok "Caddy serves it as http://$domain (local network only); Caddyfile backup: ${bak:-none, it was new}"
    else
        if [ -n "$bak" ]; then cp -a "$bak" "$cf"; else rm -f "$cf"; fi
        rm -f "$snippet"
        warn "Caddy rejected the configuration (is there already a site called $domain in $cf?). Nothing was changed. Add this inside that site yourself: reverse_proxy 127.0.0.1:$port"
    fi
}

claudeoffd_as_service() {
    runuser -u claudeoff -- /usr/local/bin/claudeoffd "$@" --config /etc/claudeoff/server.toml
}

# Chooses the dashboard user name and password: from CLAUDEOFF_ADMIN_USER / CLAUDEOFF_ADMIN_PASSWORD, or by
# asking on the terminal. The password goes to claudeoffd through a pipe, never onto a command line.
set_admin_login() {
    local user="${CLAUDEOFF_ADMIN_USER:-}" pw="${CLAUDEOFF_ADMIN_PASSWORD:-}" pw2 tries=0
    if [ -z "$pw" ]; then
        [ -r /dev/tty ] || return 1
        say "Dashboard login"
        echo "  Choose the user name and password you will use to open the dashboard in a browser."
        user="$(ask "  User name [admin]: ")"
        user="${user:-admin}"
        while [ "$tries" -lt 3 ]; do
            pw="$(ask_secret "  Password (at least 10 characters): ")"
            pw2="$(ask_secret "  Repeat the password: ")"
            if [ "$pw" != "$pw2" ]; then warn "The two passwords differ."; tries=$((tries + 1)); continue; fi
            if printf '%s\n' "$pw" | claudeoffd_as_service dashboard passwd --user "$user" >/dev/null 2>"$tmp/err"; then
                ok "dashboard login set (user name: $user)"
                return 0
            fi
            warn "$(cat "$tmp/err")"
            tries=$((tries + 1))
        done
        return 1
    fi
    user="${user:-admin}"
    printf '%s\n' "$pw" | claudeoffd_as_service dashboard passwd --user "$user" >/dev/null 2>"$tmp/err" \
        || fail "Could not set the dashboard login: $(cat "$tmp/err")"
    ok "dashboard login set (user name: $user)"
}

# Offers to call the machine "coff" and installs avahi, so http://coff.local works on macOS, Windows 10+ and Linux.
name_the_machine() {
    local want="${CLAUDEOFF_HOSTNAME:-}"
    [ "$want" = "no" ] && return 0
    if [ -z "$want" ]; then
        if avahi_running; then return 0; fi
        [ -r /dev/tty ] || return 0
        local answer
        answer="$(ask "Name this machine \"coff\" and make it reachable as coff.local on your network? [Y/n] ")"
        if printf '%s' "$answer" | grep -Eiq '^(n|no)$'; then return 0; fi
        want=coff
    fi
    if command -v hostnamectl >/dev/null 2>&1; then
        hostnamectl set-hostname "$want" || warn "Could not set the host name."
        if grep -q '^127\.0\.1\.1' /etc/hosts; then sed -i "s/^127\.0\.1\.1.*/127.0.1.1\t$want/" /etc/hosts
        else printf '127.0.1.1\t%s\n' "$want" >> /etc/hosts; fi
    fi
    if ! avahi_running; then
        if command -v apt-get >/dev/null 2>&1; then
            DEBIAN_FRONTEND=noninteractive apt-get install -y -qq avahi-daemon >/dev/null 2>&1 || warn "Could not install avahi-daemon (the name $want.local will not work; use the IP address)."
        else
            warn "Install avahi (mDNS) with your package manager to make $want.local work."
        fi
    fi
    systemctl enable --now avahi-daemon >/dev/null 2>&1 || true
    systemctl restart avahi-daemon >/dev/null 2>&1 || true
    if avahi_running; then ok "reachable as $want.local"; fi
}

avahi_running() { systemctl is-active --quiet avahi-daemon 2>/dev/null; }

fetch() {
    curl -fsSL --retry 2 --max-time 600 -o "$1" "$base/$1" || fail "Download failed: $base/$1 (is there a release with this file? CLAUDEOFF_VERSION=$version)"
}

say()  { printf '\033[36m==> %s\033[0m\n' "$1"; }
ok()   { printf '\033[32m  ✓ %s\033[0m\n' "$1"; }
warn() { printf '\033[33m  ! %s\033[0m\n' "$1"; }
fail() { printf '\033[31m  ✗ %s\033[0m\n' "$1" >&2; exit 1; }

# Like ask, without echoing what is typed.
ask_secret() {
    local reply=""
    if [ -r /dev/tty ]; then
        printf '%s' "$1" > /dev/tty
        stty -echo < /dev/tty 2>/dev/null || true
        IFS= read -r reply < /dev/tty || true
        stty echo < /dev/tty 2>/dev/null || true
        printf '\n' > /dev/tty
    fi
    printf '%s' "$reply"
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

main "$@"
