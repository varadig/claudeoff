package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/varadig/claudeoff/internal/selfupdate"
)

const aliasUsage = `usage: claudeoff alias <install|uninstall|status>

  install     make the short command "cloff" next to claudeoff (symlink, hard link or copy)
  uninstall   remove it again
  status      show whether it exists

"claudeoff update" keeps the alias current.
`

// primaryExe is the real path of the running binary; when it was started as the alias, the main binary beside it.
func primaryExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return primaryOf(exe), nil
}

func primaryOf(exe string) string {
	ext := filepath.Ext(exe)
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(exe), ext), selfupdate.AliasName) {
		sibling := filepath.Join(filepath.Dir(exe), "claudeoff"+ext)
		if _, err := os.Stat(sibling); err == nil {
			return sibling
		}
	}
	return exe
}

func cmdAlias(_ context.Context, ui *UI, args []string) error {
	if len(args) == 0 {
		ui.Printf("%s", aliasUsage)
		return errors.New("missing subcommand")
	}
	exe, err := primaryExe()
	if err != nil {
		return err
	}
	ap := selfupdate.AliasPath(exe)
	switch args[0] {
	case "install":
		kind, err := selfupdate.InstallAlias(exe)
		if err != nil {
			return err
		}
		if kind == "already set up" {
			ui.Printf("%s %s already exists (%s)\n", ui.c(cGreen, "✓"), selfupdate.AliasName, ap)
			return nil
		}
		ui.Printf("%s Created %s (%s) — `%s` now works like `claudeoff`.\n", ui.c(cGreen, "✓"), ap, kind, selfupdate.AliasName)
	case "uninstall":
		removed, err := selfupdate.RemoveAlias(exe)
		if err != nil {
			return err
		}
		if removed {
			ui.Printf("%s Removed %s\n", ui.c(cGreen, "✓"), ap)
		} else {
			ui.Printf("There is no %s next to claudeoff.\n", selfupdate.AliasName)
		}
	case "status":
		state, err := selfupdate.CheckAlias(exe)
		if err != nil {
			return err
		}
		msg := map[selfupdate.AliasState]string{
			selfupdate.AliasMissing: "not installed (run `claudeoff alias install`)",
			selfupdate.AliasOurs:    "installed",
			selfupdate.AliasStale:   "an older copy (run `claudeoff alias install` to refresh it)",
			selfupdate.AliasForeign: "a different program with that name is in the way",
		}[state]
		ui.Printf("Alias %s: %s (%s)\n", selfupdate.AliasName, msg, ap)
	default:
		ui.Printf("%s", aliasUsage)
		return errors.New("unknown alias command: " + args[0])
	}
	return nil
}
