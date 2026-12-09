# claudeoff

Hand off a Claude Code session from one machine to another on your **local network** and continue
exactly where you left off.

- **`claudeoffd`** — a small server (runs on a Banana Pi at home) that stores session snapshots, plus a
  dark-themed, searchable **dashboard**.
- **`claudeoff`** — a CLI for macOS, Windows and Linux: `push` a session, `list` what is waiting, `pull`
  / `resume` it on another machine.

It also tells you loudly when the *code* will not follow the conversation: no git repo, no GitHub remote,
uncommitted changes or unpushed commits are shown as warnings in the CLI and on the dashboard.

> **LAN only.** Never open a port forward to the server on your router. The server refuses every request
> that does not come from a loopback / RFC1918 / link-local / ULA address and makes no outbound calls.

## How it works

1. `claudeoff push` (in a project directory) packs the latest Claude Code session
   (`~/.claude/projects/<encoded-cwd>/<sessionId>.jsonl` + its side directory) into a tar.gz, collects
   the git state and warnings, and uploads it with a sha256 checksum.
2. The server stores the bundle byte-for-byte, indexes the metadata (title, prompts, project, branch,
   device) for full-text search, and shows it on the dashboard.
3. `claudeoff resume` (in the same project on another machine) downloads the latest handoff, verifies
   the checksum, rewrites the paths in the session (`cwd` etc.) to the local directory — Windows ↔ macOS
   included — places it where Claude Code expects it, records the pickup and starts
   `claude --resume <sessionId>`. An existing, different local session is never overwritten without
   `--force` (which makes a `.bak` backup first).

## Install the server (Banana Pi / any Linux box)

```bash
scripts/deploy-pi.sh root@<server-address>
```

The script cross-compiles for the server's architecture (`uname -m`), creates a `claudeoff` system user and
the data directory (`/var/lib/claudeoff`, or `CLAUDEOFF_DATA_DIR=/path` e.g. for a USB disk), installs a
hardened systemd unit and `/etc/claudeoff/server.toml` (only on first run), uploads the CLI binaries for
download, and restarts the service. See [deploy/](deploy/) for the unit, the config and an example Caddy
reverse-proxy block that serves the dashboard under a LAN name such as `coff.lan`.

## Add a machine

No token to copy: the setup script finds the server on the network, installs `claudeoff` and registers the
machine itself.

1. On the dashboard open **Machines** and press **Allow one new machine** (or on the server:
   `sudo -u claudeoff claudeoffd enroll open --config /etc/claudeoff/server.toml`). Registration then
   stays open for 10 minutes and accepts exactly one machine.
2. On the new machine:
   - **macOS / Linux** (Terminal, not with sudo):
     ```bash
     curl -fsSL http://coff.lan/download/setup.sh | bash
     ```
   - **Windows** (PowerShell, not as administrator):
     ```powershell
     & ([scriptblock]::Create((irm http://coff.lan/download/setup.ps1)))
     ```
   Or from a clone of this repo: `bash scripts/setup.sh` / `scripts\setup.ps1`.

The script looks for the server by name (`cloff.lan`, `coff.lan`, `cloff.local`), then scans the local
/24 for a claudeoff server (ports 7777 and 80). A server found by scanning has to be confirmed, because
the script then downloads and runs a program from it. Pass `--server <url>` (`-Server` on Windows) to skip
discovery, `--name <name>` to choose the machine name (default: the host name).

Registration is controlled by `enrollment` in `server.toml`:

| value | meaning |
| --- | --- |
| `"window"` (default) | only while a window is open (dashboard button or `claudeoffd enroll open [--ttl 10m] [--count 1]`) |
| `"open"` | any machine on the local network can register at any time (rate-limited) |
| `"totp"` | any time, but only with a valid two-factor code (needs `claudeoffd totp setup`) |
| `"off"` | no self-registration; use `claudeoffd device add <name>` and `claudeoff login <server> <token>` |

### Two-factor codes and the dashboard login

```bash
sudo -u claudeoff claudeoffd totp setup --config /etc/claudeoff/server.toml       # prints a QR code to scan with an authenticator app (--light on a light terminal)
sudo -u claudeoff claudeoffd dashboard passwd --config /etc/claudeoff/server.toml # password login for the dashboard
```

- **TOTP** (standard 6-digit codes, any authenticator app). Once set up, registering a machine needs a
  code in every mode (the setup scripts ask for it), in addition to the window if the mode is `"window"`.
  Setup is saved only after you type a valid code, so a typo cannot lock you out. Each code works once, and
  five wrong codes a minute lock registration for the rest of that minute.
- **Dashboard login**: without a password the dashboard is open to the whole LAN (it shows session
  contents). With one, every page needs a login (password, plus a code if TOTP is set up; sessions last 7
  days). The CLI/API keep using their tokens; the setup scripts and CLI downloads stay public so new machines
  can fetch them. `claudeoffd dashboard disable` and `claudeoffd totp disable` turn them off again.
- The same TOTP secret protects both, and a code is single-use: after you log in, registering a machine in
  the same 30 seconds needs the next code.
- Passwords are stored as salted PBKDF2-SHA256 hashes. The TOTP secret has to be stored readable (the server
  must compute codes) in the SQLite database in the data directory, so protect that directory (it is `0700`).

Security: the registration endpoint hands out a token to whoever asks while it is open, and the LAN
filter is the only other check. Anyone on your local network (guest Wi-Fi, a compromised smart device)
could register during the window and then read every uploaded session. Keep the window short, close it
after use, and prefer `"window"` over `"open"`. Tokens and bundles travel over plain HTTP on the LAN like
all other API traffic.

## Daily use

```bash
claudeoff push                      # upload the latest session of the current project
claudeoff list                      # what is waiting (also: --project . --device --status -q)
claudeoff resume                    # take over the latest handoff of the current project
claudeoff pull <id> --resume        # take over a specific handoff (id or 4+ char prefix)
claudeoff map <project-key> <dir>   # remember where a project lives on this machine
```

The dashboard (`http://coff.lan`) shows every handoff: source machine, project, branch@commit, when it
arrived and **how old the session state is**, status (waiting / picked up by … / superseded / archived)
and the warnings, with full-text search and filters.

### Updating

```bash
claudeoff update --check    # is there a newer release?
claudeoff update            # replace this binary with the latest release
```

The binary is downloaded from the GitHub release over https, verified against the release's `SHA256SUMS`
(and GitHub's own digest), run once to confirm it works, and only then swapped in; the previous binary stays
next to it as `claudeoff.old`. Nothing is checked or downloaded unless you run the command. `--version v0.1.0`
installs a specific release (also an older one), `--pre` includes pre-releases. The server (`claudeoffd`)
is updated with `scripts/deploy-pi.sh`.

### Short command

```bash
claudeoff alias install     # makes `cloff` next to claudeoff; same program, kept current by `update`
```

### Push back automatically when you exit

```bash
claudeoff hook install      # once per machine; `claudeoff hook uninstall` removes it again
```

This adds a Claude Code `SessionEnd` hook to `~/.claude/settings.json` (a backup is saved next to it, other
hooks and keys are left alone). `claudeoff resume` / `pull --resume` mark the Claude Code process they start,
so when you exit **that** session it is pushed back to the server automatically, in the background and after
Claude Code has exited (the hook itself returns immediately because Claude Code kills slow exit hooks).
Sessions you started any other way are never pushed. The result is logged to `hook.log` next to the CLI
config (`claudeoff hook status` shows the last lines); set `CLAUDEOFF_NO_AUTOPUSH=1` to skip it for one run.

### Context size

`push`, `pull` and the dashboard show how large the model context of a session is (read from the token
usage Claude Code records, no model call involved). A large context (150k+ tokens) is re-read uncached on
the first reply after resuming on another machine, so `push` suggests running `/compact` in Claude Code
first; the compaction is part of the session file and travels with it. `claudeoff` never compacts or
rewrites a session itself.

### Warnings

| Code | Meaning |
|---|---|
| `NO_GIT` | The project is not a git repo — the code will not reach the other machine. |
| `NO_GITHUB_REMOTE` | There is no GitHub `origin`. |
| `DIRTY_TREE` | Uncommitted changes. |
| `UNPUSHED` | Unpushed commits, no upstream, or detached HEAD. |
| `SESSION_ACTIVE` | The session was still running when it was pushed. |
| `VERSION_MISMATCH` | Claude Code versions differ between the two machines. |

## Development

Requires Go 1.26+.

```bash
make build   # bin/claudeoff, bin/claudeoffd
make test    # go test ./...
make lint    # go vet + staticcheck (if installed)
make dist    # all target platforms into dist/
go run ./cmd/claudeoffd --data ./tmp/data --listen 127.0.0.1:7777
```

### Releases

CI (`.github/workflows/ci.yml`) runs vet, tests (Linux, macOS, Windows), staticcheck and a cross-build of
every target on each push and pull request. Pushing a tag builds all binaries and publishes them, with
`SHA256SUMS`, as a GitHub Release (`.github/workflows/release.yml`):

```bash
git tag v0.1.0 && git push origin v0.1.0
```
