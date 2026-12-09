package cli

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/varadig/claudeoff/internal/client"
)

func cmdLogin(ctx context.Context, ui *UI, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: claudeoff login <server-url> <token>   (e.g. http://coff.lan)")
	}
	server, err := normalizeServer(args[0])
	if err != nil {
		return err
	}
	return finishLogin(ctx, ui, server, strings.TrimSpace(args[1]))
}

func normalizeServer(s string) (string, error) {
	server := strings.TrimRight(strings.TrimSpace(s), "/")
	if !strings.Contains(server, "://") {
		server = "http://" + server
	}
	if u, err := url.Parse(server); err != nil || u.Host == "" {
		return "", errors.New("invalid server URL: " + s)
	}
	return server, nil
}

// finishLogin tests the token and saves the config; shared by login and enroll.
func finishLogin(ctx context.Context, ui *UI, server, token string) error {
	api := client.NewAPI(server, token)
	h, err := api.Health(ctx)
	if err != nil {
		return err
	}
	dev, err := api.WhoAmI(ctx)
	if err != nil {
		return err
	}
	path, err := client.ConfigPath()
	if err != nil {
		return err
	}
	c, _ := client.LoadConfig(path) // the existing [paths] map is kept
	c.Server, c.Token, c.DeviceName = server, token, dev.Name
	if err := c.Save(path); err != nil {
		return err
	}
	ui.Printf("%s Connected to %s (server %s), this machine: %s\n   Config: %s\n",
		ui.c(cGreen, "✓"), server, h.Version, ui.c(cBold, dev.Name), path)
	return nil
}
