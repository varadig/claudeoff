#!/usr/bin/env bash
# Install / update claudeoffd on a Linux server (e.g. a Raspberry/Banana Pi).
# Usage: [CLAUDEOFF_DATA_DIR=/path] scripts/deploy-pi.sh <ssh-target>   (e.g. root@192.168.1.10)
# CLAUDEOFF_DATA_DIR defaults to /var/lib/claudeoff; a different directory (e.g. on a USB disk)
# gets a systemd drop-in that allows writing there and waits for its mount.
# Idempotent: the first run creates the user, the directories, the config and the unit;
# later runs only replace the binary (an existing config is never overwritten).
set -euo pipefail

TARGET="${1:-}"
[ -n "$TARGET" ] || { echo "usage: [CLAUDEOFF_DATA_DIR=/path] $0 <ssh-target>" >&2; exit 2; }
DATA_DIR="${CLAUDEOFF_DATA_DIR:-/var/lib/claudeoff}"
case "$DATA_DIR" in /*) ;; *) echo "CLAUDEOFF_DATA_DIR must be an absolute path" >&2; exit 2 ;; esac
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GO="${GO:-go}"
command -v "$GO" >/dev/null || GO="$HOME/sdk/go/bin/go"

arch="$(ssh "$TARGET" uname -m)"
case "$arch" in
  aarch64|arm64) goarch=arm64; goarm= ;;
  armv7l|armv6l) goarch=arm;   goarm=7 ;;
  x86_64)        goarch=amd64; goarm= ;;
  *) echo "unknown architecture: $arch" >&2; exit 1 ;;
esac

version="$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
echo "==> building: linux/$goarch${goarm:+ v$goarm} ($version)"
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
sed '1s/^\xEF\xBB\xBF//' "$ROOT/scripts/setup.ps1" > "$out/downloads/setup.ps1"
cp "$ROOT/scripts/setup.sh" "$out/downloads/setup.sh"

echo "==> uploading: $TARGET"
scp -q "$out/claudeoffd" "$ROOT/deploy/claudeoffd.service" "$ROOT/deploy/server.toml" "$TARGET:/tmp/"
ssh "$TARGET" 'rm -rf /tmp/claudeoff-downloads && mkdir -m 0700 /tmp/claudeoff-downloads'
scp -q "$out"/downloads/* "$TARGET:/tmp/claudeoff-downloads/"

ssh "$TARGET" "DATA_DIR='$DATA_DIR' DATA_DIR_EXPLICIT='${CLAUDEOFF_DATA_DIR:-}' bash -s" <<'REMOTE'
set -euo pipefail
id claudeoff >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin claudeoff
install -d -o claudeoff -g claudeoff -m 0700 "$DATA_DIR"
install -d -m 0755 /etc/claudeoff
if [ ! -f /etc/claudeoff/server.toml ]; then
  sed "s|^data_dir = .*|data_dir = \"$DATA_DIR\"|" /tmp/server.toml > /etc/claudeoff/server.toml
  chmod 0644 /etc/claudeoff/server.toml
elif [ -n "${DATA_DIR_EXPLICIT:-}" ]; then
  # The unit's write access follows CLAUDEOFF_DATA_DIR (drop-in below), so the existing config must too.
  sed -i "s|^data_dir = .*|data_dir = \"$DATA_DIR\"|" /etc/claudeoff/server.toml
fi
install -m 0755 /tmp/claudeoffd /usr/local/bin/claudeoffd
install -m 0644 /tmp/claudeoffd.service /etc/systemd/system/claudeoffd.service
dropin=/etc/systemd/system/claudeoffd.service.d/data-dir.conf
if [ "$DATA_DIR" != /var/lib/claudeoff ]; then
  install -d -m 0755 "$(dirname "$dropin")"
  # The empty ReadWritePaths= resets the list inherited from the main unit.
  printf '[Unit]\nRequiresMountsFor=%s\n\n[Service]\nReadWritePaths=\nReadWritePaths=%s\n' "$DATA_DIR" "$DATA_DIR" > "$dropin"
else
  rm -f "$dropin"
fi
install -d -o claudeoff -g claudeoff -m 0755 "$DATA_DIR/downloads"
rm -f "$DATA_DIR/downloads/setup-windows.ps1" "$DATA_DIR/downloads/setup-macos.sh"
install -o claudeoff -g claudeoff -m 0644 /tmp/claudeoff-downloads/* "$DATA_DIR/downloads/"
rm -rf /tmp/claudeoffd /tmp/server.toml /tmp/claudeoffd.service /tmp/claudeoff-downloads
systemctl daemon-reload
systemctl enable --quiet claudeoffd
systemctl restart claudeoffd
# A migration on a slow disk can take a while: wait until the server answers.
for i in $(seq 1 40); do curl -fsS --max-time 2 http://127.0.0.1:7777/api/v1/health >/dev/null 2>&1 && break; sleep 1; done
systemctl is-active claudeoffd
curl -fsS --max-time 5 http://127.0.0.1:7777/api/v1/health && echo
echo
echo "Dashboard password: choose it in the browser with this link (shown only while no password is set):"
runuser -u claudeoff -- /usr/local/bin/claudeoffd dashboard setup-url --config /etc/claudeoff/server.toml || true
REMOTE
