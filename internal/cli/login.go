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
		return errors.New("használat: claudeoff login <szerver-url> <token>   (pl. http://cod.lan)")
	}
	server, token := strings.TrimRight(args[0], "/"), strings.TrimSpace(args[1])
	if !strings.Contains(server, "://") {
		server = "http://" + server
	}
	if u, err := url.Parse(server); err != nil || u.Host == "" {
		return errors.New("érvénytelen szerver URL: " + args[0])
	}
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
	c, _ := client.LoadConfig(path) // a meglévő [paths] térkép megmarad
	c.Server, c.Token, c.DeviceName = server, token, dev.Name
	if err := c.Save(path); err != nil {
		return err
	}
	ui.Printf("%s Kapcsolódva: %s (szerver %s), ez a gép: %s\n   Konfig: %s\n",
		ui.c(cGreen, "✓"), server, h.Version, ui.c(cBold, dev.Name), path)
	return nil
}
