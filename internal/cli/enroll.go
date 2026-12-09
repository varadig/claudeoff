package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/protocol"
)

func cmdEnroll(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("enroll", ui)
	name := fs.String("name", "", "machine name (default: this machine's host name)")
	code := fs.String("code", "", "two-factor code from your authenticator app (asked for if the server needs one)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) != 1 {
		return errors.New("usage: claudeoff enroll <server-url> [--name NAME] [--code 123456]")
	}
	server, err := normalizeServer(rest[0])
	if err != nil {
		return err
	}
	if *name == "" {
		*name = defaultMachineName()
	}
	api := client.NewAPI(server, "")
	var res protocol.EnrollResponse
	for attempt := 0; ; attempt++ {
		res, err = api.Enroll(ctx, *name, *code)
		var ae *client.APIError
		if err == nil || !errors.As(err, &ae) || ae.Status != http.StatusUnauthorized {
			break
		}
		// 401: a code is needed, or the one we sent was wrong. Ask again, three tries at most.
		if !ui.Interactive || attempt >= 3 {
			return fmt.Errorf("%w (pass the code with --code)", err)
		}
		if *code != "" {
			ui.Printf("%s %s\n", ui.c(cYellow, "!"), ae.Message)
		}
		ui.Printf("Two-factor code: ")
		line, _ := ui.line()
		*code = strings.TrimSpace(line)
	}
	if err != nil {
		return err
	}
	ui.Printf("%s Registered as %s\n", ui.c(cGreen, "✓"), ui.c(cBold, res.Device.Name))
	return finishLogin(ctx, ui, server, res.Token)
}

// defaultMachineName is the host name reduced to what the server accepts.
func defaultMachineName() string {
	h, _ := os.Hostname()
	return sanitizeMachineName(h)
}

func sanitizeMachineName(h string) string {
	h, _, _ = strings.Cut(h, ".")
	var b strings.Builder
	for _, r := range h {
		if r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	n := strings.Trim(b.String(), "-")
	if n == "" {
		return "machine"
	}
	return n[:min(len(n), 64)]
}
