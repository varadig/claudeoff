# claudeoff

Csak helyi hálózaton működő Claude Code session handoff: Banana Pi szerver + dashboard + CLI.

- Szabályok: [CLAUDE.md](CLAUDE.md)
- Követelmények: [specification.md](specification.md)
- Review: [review.md](review.md)
- Indító prompt: [PROMPT.md](PROMPT.md)

> Ne nyiss port forwardot a routeren: a szerver kizárólag a helyi hálózatnak szól.

## Windows gép beállítása

1. A Pi-n kérj tokent a géphez:
   `sudo -u claudeoff claudeoffd device add <gépnév> --config /etc/claudeoff/server.toml`
2. A Windows gépen PowerShellben (nem rendszergazdaként):
   ```powershell
   & ([scriptblock]::Create((irm http://cod.lan/download/setup-windows.ps1))) -Token <token>
   ```
   vagy a repóból: `powershell -ExecutionPolicy Bypass -File scripts\setup-windows.ps1 -Token <token>`

A script ([scripts/setup-windows.ps1](scripts/setup-windows.ps1)) letölti a `claudeoff.exe`-t a
`%LOCALAPPDATA%\claudeoff\bin` mappába és a PATH-ra teszi, ha a `cod.lan` nem oldható fel, felajánlja a
hosts-bejegyzést, belép a szerverre, és kilistázza az átvehető munkákat. Utána egy projekt mappájában:
`claudeoff resume`.
