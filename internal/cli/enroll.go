package cli

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/varadig/claudeoff/internal/client"
)

func cmdEnroll(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("enroll", ui)
	name := fs.String("name", "", "machine name (default: this machine's host name)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) != 1 {
		return errors.New("usage: claudeoff enroll <server-url> [--name NAME]")
	}
	server, err := normalizeServer(rest[0])
	if err != nil {
		return err
	}
	if *name == "" {
		*name = defaultMachineName()
	}
	res, err := client.NewAPI(server, "").Enroll(ctx, *name)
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
