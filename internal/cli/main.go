package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/version"
)

const usage = `claudeoff — Claude Code sessionök átadása gépek között (helyi hálózat)

Parancsok:
  login <szerver-url> <token>      konfig mentése, kapcsolat teszt (pl. http://cod.lan)
  push [--session ID|--latest] [--dir MAPPA] [--note "..."] [--with-history] [--yes]
                                   a session feltöltése (alap: az aktuális mappa legutóbbi sessionje)
  list [--project .|KULCS] [--device NÉV] [--status waiting] [-q SZÖVEG] [--json]
  pull [ID|--latest] [--project .|KULCS] [--into MAPPA] [--resume] [--force]
                                   handoff letöltése és elhelyezése (útvonal-átírással)
  resume [--into MAPPA] [--force]  = pull --latest --project . --resume
  map <projekt-kulcs> <mappa>      a projekt helyi mappájának megjegyzése
  version

Hamarosan: status, doctor.
`

// Main is the CLI entry point; the return value is the exit code.
func Main(args []string, ui *UI) int {
	if len(args) == 0 {
		fmt.Fprint(ui.Err, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "login":
		err = cmdLogin(ctx, ui, rest)
	case "push":
		err = cmdPush(ctx, ui, rest)
	case "list", "ls":
		err = cmdList(ctx, ui, rest)
	case "pull":
		err = cmdPull(ctx, ui, rest)
	case "resume":
		err = cmdResume(ctx, ui, rest)
	case "map":
		err = cmdMap(ui, rest)
	case "version", "--version":
		ui.Printf("claudeoff %s\n", version.Version)
	case "help", "-h", "--help":
		ui.Printf("%s", usage)
	default:
		fmt.Fprintf(ui.Err, "ismeretlen parancs: %s\n\n%s", cmd, usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errAborted):
		fmt.Fprintln(ui.Err, "Megszakítva.")
		return 1
	}
	fmt.Fprintln(ui.Err, "hiba:", err)
	return 1
}

var errAborted = errors.New("megszakítva")

// connect loads the config and returns an API client.
func connect() (client.Config, *client.API, error) {
	path, err := client.ConfigPath()
	if err != nil {
		return client.Config{}, nil, err
	}
	c, err := client.LoadConfig(path)
	if err != nil {
		return c, nil, err
	}
	return c, client.NewAPI(c.Server, c.Token), nil
}

func newFlags(name string, ui *UI) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(ui.Err)
	return fs
}
