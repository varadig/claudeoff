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

const usage = `claudeoff — hand Claude Code sessions between machines (local network)

Commands:
  login <server-url> <token>      save the config, test the connection (e.g. http://coff.lan)
  enroll <server-url> [--name NAME] [--code N]  register this machine on the server (no token to copy; the server
                                   must allow it: dashboard Machines page) and log in
  push [--session ID|--latest] [--dir MAPPA] [--note "..."] [--with-history] [--yes]
                                   upload a session (default: the latest session of the current directory)
  list [--project .|KEY] [--device NAME] [--status waiting] [-q TEXT] [--json]
  pull [ID|--latest] [--project .|KEY] [--into DIR] [--resume] [--force]
                                   download and install a handoff (with path rewriting)
  resume [--into DIR] [--force]  = pull --latest --project . --resume
  map <project-key> <dir>      remember where a project lives on this machine
  hook install|uninstall|status  push a resumed session back automatically when you exit it
  update [--check] [--pre] [--version TAG] [--force]
                                   replace this binary with the latest GitHub release
  alias install|uninstall|status  the short command "cloff" (same program)
  doctor [--fix]                  check the login, connection, clock, versions, hook and alias; says what to do
  setup                           first-time tidy-up on this machine: hook and short command (the setup script runs it)
  version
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
	case "enroll":
		err = cmdEnroll(ctx, ui, rest)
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
	case "hook":
		err = cmdHook(ctx, ui, rest)
	case "update":
		err = cmdUpdate(ctx, ui, rest)
	case "alias":
		err = cmdAlias(ctx, ui, rest)
	case "doctor":
		err = cmdDoctor(ctx, ui, rest)
	case "setup":
		err = cmdDoctor(ctx, ui, append([]string{"--fix"}, rest...))
	case "version", "--version":
		ui.Printf("claudeoff %s\n", version.Version)
	case "help", "-h", "--help":
		ui.Printf("%s", usage)
	default:
		fmt.Fprintf(ui.Err, "unknown command: %s\n\n%s", cmd, usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errAborted):
		fmt.Fprintln(ui.Err, "Aborted.")
		return 1
	}
	fmt.Fprintln(ui.Err, "error:", err)
	return 1
}

var errAborted = errors.New("aborted")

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
