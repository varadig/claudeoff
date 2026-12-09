package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/store"
)

// dashboardCmd manages the dashboard login. Until a password is set the dashboard is open to the LAN.
func dashboardCmd(args []string, stdout io.Writer, stdin io.Reader) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: dashboard passwd|status|disable")
	}
	sub := args[0]
	c, _, err := loadFlags("dashboard "+sub, args[1:])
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
	case "status":
		hash, err := st.DashboardPasswordHash(ctx)
		if err != nil {
			return err
		}
		secret, _ := st.TOTPSecret(ctx)
		switch {
		case hash == "":
			fmt.Fprintln(stdout, "Dashboard login: off (anyone on the local network can open the dashboard)")
		case secret == "":
			fmt.Fprintln(stdout, "Dashboard login: password only (run claudeoffd totp setup to add a code)")
		default:
			fmt.Fprintln(stdout, "Dashboard login: password + authenticator code")
		}
	case "disable":
		if err := st.ClearDashboardPassword(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Dashboard login turned off; all login sessions ended.")
	case "passwd":
		pw, err := readNewPassword(stdout, stdin)
		if err != nil {
			return err
		}
		hash, err := passhash.Hash(pw)
		if err != nil {
			return err
		}
		if err := st.SetDashboardPasswordHash(ctx, hash); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Dashboard password set; all earlier login sessions ended.")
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
