package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/totp"
)

// totpCmd manages the TOTP secret. setup only saves it after the user proves the authenticator app
// works by typing a current code, so a typo cannot lock machines out of registering.
func totpCmd(args []string, stdout io.Writer, stdin io.Reader) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: totp setup|status|disable")
	}
	sub, rest := args[0], args[1:]
	reset, light := false, false
	var shared []string
	for _, a := range rest {
		if a == "--reset" {
			reset = true
		} else if a == "--light" {
			light = true // light terminal background: print dark modules as dark
		} else {
			shared = append(shared, a)
		}
	}
	c, _, err := loadFlags("totp "+sub, shared)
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
	existing, err := st.TOTPSecret(ctx)
	if err != nil {
		return err
	}
	switch sub {
	case "status":
		if existing == "" {
			fmt.Fprintln(stdout, "Two-factor codes: not set up")
		} else {
			fmt.Fprintln(stdout, "Two-factor codes: set up (required to register machines and to log in to the dashboard)")
		}
	case "disable":
		if err := st.ClearTOTP(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Two-factor codes disabled.")
	case "setup":
		if existing != "" && !reset {
			return errors.New("two-factor codes are already set up; use --reset to replace the secret")
		}
		secret, err := totp.NewSecret()
		if err != nil {
			return err
		}
		uri := totp.URI("claudeoff", "server", secret)
		fmt.Fprint(stdout, "Scan this with your authenticator app (Google Authenticator, 1Password, Authy, ...):\n\n")
		if qr, err := qrcode.New(uri, qrcode.Medium); err == nil {
			// ToSmallString(true) suits the usual dark terminal; --light flips it.
			fmt.Fprintln(stdout, qr.ToSmallString(!light))
		}
		fmt.Fprintf(stdout, "Or enter it by hand:\n  Secret: %s\n  Link:   %s\n\n", groupSecret(secret), uri)
		fmt.Fprint(stdout, "Type the current 6-digit code to confirm it works: ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if _, ok := totp.Verify(secret, line, time.Now()); !ok {
			return errors.New("that code is wrong, nothing was saved (check the app and the clock, then run setup again)")
		}
		if err := st.SetTOTPSecret(ctx, secret); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Saved. Registering a machine now needs a code.")
	default:
		return fmt.Errorf("unknown subcommand: totp %s", sub)
	}
	return nil
}

func groupSecret(s string) string {
	var parts []string
	for len(s) > 4 {
		parts = append(parts, s[:4])
		s = s[4:]
	}
	return strings.Join(append(parts, s), " ")
}
