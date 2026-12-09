#!/usr/bin/env bash
# Install / update claudeoffd on the Pi.
# Usage: scripts/deploy-pi.sh [ssh-target]   (default: root@192.168.1.110)
# Idempotent: the first run creates the user, the directories, the config and the unit;
# later runs only replace the binary (an existing config is never overwritten).
set -euo pipefail

TARGET="${1:-root@192.168.1.110}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GO="${GO:-go}"
command -v "$GO" >/dev/null || GO="$HOME/sdk/go/bin/go"

arch="$(ssh "$TARGET" uname -m)"
case "$arch" in
  aarch64|arm64) goarch=arm64; goarm= ;;
  armv7l|armv6l) goarch=arm;   goarm=7 ;;
  x86_64)        goarch=amd64; goarm= ;;
  *) echo "ismeretlen architektúra: $arch" >&2; exit 1 ;;
esac

version="$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
echo "==> fordítás: linux/$goarch${goarm:+ v$goarm} ($version)"
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOARM=$goarm "$GO" build -trimpath \
  -ldflags "-s -w -X github.com/varadig/claudeoff/internal/version.Version=$version" \
  -o "$out/claudeoffd" ./cmd/claudeoffd)

# The CLI binaries can be downloaded from the dashboard (Devices page).
mkdir -p "$out/downloads"
for t in windows/amd64 darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  os=${t%/*}; a=${t#*/}; ext=; [ "$os" = windows ] && ext=.exe
  echo "==> CLI: $os/$a"
  (cd "$ROOT" && CGO_ENABLED=0 GOOS=$os GOARCH=$a "$GO" build -trimpath \
    -ldflags "-s -w -X github.com/varadig/claudeoff/internal/version.Version=$version" \
    -o "$out/downloads/claudeoff-$os-$a$ext" ./cmd/claudeoff)
done

# The copy in the repo has a UTF-8 BOM (needed for running it locally on Windows PowerShell 5.1); it is
# stripped from the downloadable copy, because when fetched with irm the BOM would land at the start of the text, before the param block.
# There the encoding is declared by the server's Content-Type header (charset=utf-8).
sed '1s/^\xEF\xBB\xBF//' "$ROOT/scripts/setup-windows.ps1" > "$out/downloads/setup-windows.ps1"

echo "==> feltöltés: $TARGET"
scp -q "$out/claudeoffd" "$ROOT/deploy/claudeoffd.service" "$ROOT/deploy/server.toml" "$TARGET:/tmp/"
ssh "$TARGET" 'rm -rf /tmp/claudeoff-downloads && mkdir -m 0700 /tmp/claudeoff-downloads'
scp -q "$out"/downloads/* "$TARGET:/tmp/claudeoff-downloads/"

ssh "$TARGET" 'bash -s' <<'REMOTE'
set -euo pipefail
id claudeoff >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin claudeoff
install -d -o claudeoff -g claudeoff -m 0700 /mnt/media/claudeoff
install -d -m 0755 /etc/claudeoff
[ -f /etc/claudeoff/server.toml ] || install -m 0644 /tmp/server.toml /etc/claudeoff/server.toml
install -m 0755 /tmp/claudeoffd /usr/local/bin/claudeoffd
install -m 0644 /tmp/claudeoffd.service /etc/systemd/system/claudeoffd.service
install -d -o claudeoff -g claudeoff -m 0755 /mnt/media/claudeoff/downloads
install -o claudeoff -g claudeoff -m 0644 /tmp/claudeoff-downloads/* /mnt/media/claudeoff/downloads/
rm -rf /tmp/claudeoffd /tmp/server.toml /tmp/claudeoffd.service /tmp/claudeoff-downloads
systemctl daemon-reload
systemctl enable --quiet claudeoffd
systemctl restart claudeoffd
sleep 1
systemctl is-active claudeoffd
REMOTE

echo "==> ellenőrzés"
curl -fsS --max-time 5 http://cod.lan/api/v1/health && echo
