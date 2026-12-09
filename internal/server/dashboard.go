package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"

	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/store"
)

// dashboardCmd manages the dashboard login. Until a password is set the dashboard shows only the setup page.
func dashboardCmd(args []string, stdout io.Writer, stdin io.Reader) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: dashboard passwd [--user NAME]|status|setup-url|reset")
	}
	sub := args[0]
	user, rest := "", []string{}
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--user" && i+1 < len(args):
			user = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--user="):
			user = strings.TrimPrefix(args[i], "--user=")
		default:
			rest = append(rest, args[i])
		}
	}
	c, _, err := loadFlags("dashboard "+sub, rest)
	if err != nil {
		return err
	}
	if err := checkDataOwner(c.DataDir); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, c.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	switch sub {
	case "setup-url":
		tok, err := st.SetupToken(ctx)
		if err != nil {
			return err
		}
		if tok == "" {
			fmt.Fprintln(stdout, "The dashboard password is already set. To choose a new one: claudeoffd dashboard passwd")
			return nil
		}
		fmt.Fprintln(stdout, SetupURL(c.Listen, tok))
	case "status":
		hash, err := st.DashboardPasswordHash(ctx)
		if err != nil {
			return err
		}
		secret, _ := st.TOTPSecret(ctx)
		switch {
		case hash == "":
			fmt.Fprintln(stdout, "Dashboard password: not set yet (the dashboard shows only the setup page; see: claudeoffd dashboard setup-url)")
		case secret == "":
			u, _ := st.DashboardUser(ctx)
			fmt.Fprintf(stdout, "Dashboard login: user %s, password only (run claudeoffd totp setup to add a code)\n", u)
		default:
			u, _ := st.DashboardUser(ctx)
			fmt.Fprintf(stdout, "Dashboard login: user %s, password + authenticator code\n", u)
		}
	case "reset", "disable":
		if err := st.ClearDashboardPassword(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Dashboard password removed; all login sessions ended. The dashboard shows only the setup page until a new one is chosen (claudeoffd dashboard setup-url).")
	case "passwd":
		pw, err := readNewPassword(stdout, stdin)
		if err != nil {
			return err
		}
		hash, err := passhash.Hash(pw)
		if err != nil {
			return err
		}
		if user == "" {
			if user, err = st.DashboardUser(ctx); err != nil {
				return err
			}
		}
		if err := st.SetDashboardCredentials(ctx, user, hash); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Dashboard login set (user name: %s); all earlier login sessions ended.\n", user)
	default:
		return fmt.Errorf("unknown subcommand: dashboard %s", sub)
	}
	return nil
}

// readNewPassword asks twice on a terminal (echo off); from a pipe it reads one line.
func readNewPassword(stdout io.Writer, stdin io.Reader) (string, error) {
	f, isFile := stdin.(*os.File)
	tty := false
	if isFile {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			tty = true
		}
	}
	r := bufio.NewReader(stdin)
	ask := func(prompt string) (string, error) {
		fmt.Fprint(stdout, prompt)
		if tty {
			off := exec.Command("stty", "-echo")
			off.Stdin = f
			if off.Run() == nil {
				defer func() {
					on := exec.Command("stty", "echo")
					on.Stdin = f
					on.Run()
					fmt.Fprintln(stdout)
				}()
			}
		}
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password given")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	pw, err := ask("New dashboard password: ")
	if err != nil {
		return "", err
	}
	if tty {
		again, err := ask("Repeat it: ")
		if err != nil {
			return "", err
		}
		if again != pw {
			return "", errors.New("the two passwords differ, nothing was changed")
		}
	}
	return pw, nil
}

// SetupURL is the address of the first-run page, with the host name as seen from the LAN.
func SetupURL(listen, token string) string {
	_, port, _ := net.SplitHostPort(listen)
	host, _ := os.Hostname()
	if host == "" {
		host = "<server-address>"
	}
	if port == "" || port == "80" {
		return "http://" + host + "/setup?token=" + token
	}
	return "http://" + host + ":" + port + "/setup?token=" + token
}
