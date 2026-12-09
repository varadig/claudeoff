package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/claudecfg"
	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/selfupdate"
	"github.com/varadig/claudeoff/internal/version"
)

const doctorUsage = `usage: claudeoff doctor [--fix]

Checks this machine step by step: the saved login, the connection to the server, the token, the clock,
the versions, git, Claude Code, the automatic push hook and the short command. Every problem comes with
what to do about it. --fix offers to set up the hook and the short command.
`

// maxClockSkew is how far this machine's clock may be from the server's before it is reported.
const maxClockSkew = 2 * time.Minute

type check struct {
	ui                 *UI
	problems, warnings int
}

func (c *check) ok(format string, a ...any) {
	c.ui.Printf("  %s %s\n", c.ui.c(cGreen, "✓"), fmt.Sprintf(format, a...))
}
func (c *check) warn(what, todo string) {
	c.warnings++
	c.ui.Printf("  %s %s\n", c.ui.c(cYellow, "!"), what)
	if todo != "" {
		c.ui.Printf("      %s %s\n", c.ui.c(cDim, "→"), todo)
	}
}
func (c *check) fail(what, todo string) {
	c.problems++
	c.ui.Printf("  %s %s\n", c.ui.c(cRed, "✗"), what)
	if todo != "" {
		c.ui.Printf("      %s %s\n", c.ui.c(cDim, "→"), todo)
	}
}

func cmdDoctor(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("doctor", ui)
	fix := fs.Bool("fix", false, "offer to set up the hook and the short command")
	if err := fs.Parse(args); err != nil {
		ui.Printf("%s", doctorUsage)
		return err
	}
	c := &check{ui: ui}
	ui.Printf("claudeoff %s\n\n", version.Version)

	ui.Printf("%s\n", ui.c(cBold, "Login and server"))
	cfgPath, err := client.ConfigPath()
	if err != nil {
		return err
	}
	cfg, err := client.LoadConfig(cfgPath)
	var api *client.API
	switch {
	case errors.Is(err, client.ErrNoConfig):
		c.fail("this machine is not registered with a server yet", "run the setup script from the dashboard (Machines page), or: claudeoff enroll <server-address>")
	case err != nil:
		c.fail(err.Error(), "fix or delete "+cfgPath+" and register again: claudeoff enroll <server-address>")
	default:
		c.ok("login saved (%s)", cfgPath)
		api = client.NewAPI(cfg.Server, cfg.Token)
	}
	if api != nil {
		doctorServer(ctx, c, api, cfg)
	}

	ui.Printf("\n%s\n", ui.c(cBold, "This machine"))
	if p, err := exec.LookPath("git"); err == nil {
		c.ok("git: %s", p)
	} else {
		c.warn("git is not on the PATH", "install git; projects are cloned and pushed with it, the code does not travel with the conversation")
	}
	if p, err := exec.LookPath("claude"); err == nil {
		c.ok("claude: %s", p)
	} else {
		c.fail("Claude Code (claude) is not on the PATH", "install Claude Code, otherwise `claudeoff resume` cannot start it")
	}
	doctorHook(ctx, c, *fix)
	doctorAlias(ctx, c, *fix)

	ui.Printf("\n")
	switch {
	case c.problems > 0:
		ui.Printf("%s\n", ui.c(cRed, fmt.Sprintf("%d problem(s), %d warning(s).", c.problems, c.warnings)))
		return errors.New("doctor found problems")
	case c.warnings > 0:
		ui.Printf("%s\n", ui.c(cYellow, fmt.Sprintf("Works, with %d warning(s).", c.warnings)))
	default:
		ui.Printf("%s\n", ui.c(cGreen, "Everything is fine."))
	}
	return nil
}

func doctorServer(ctx context.Context, c *check, api *client.API, cfg client.Config) {
	h, err := api.Health(ctx)
	if err != nil {
		c.fail(strings.SplitN(err.Error(), "\n", 2)[0], "same Wi-Fi/network as the server? Try the server's IP address: claudeoff enroll http://<ip>:7777 (or ask whoever runs the server)")
		return
	}
	c.ok("server %s answers (version %s)", cfg.Server, h.Version)
	dev, err := api.WhoAmI(ctx)
	var ae *client.APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		c.fail("the server does not accept this machine's token (revoked, or the server was reinstalled)", "register the machine again: claudeoff enroll "+cfg.Server)
		return
	case err != nil:
		c.fail(err.Error(), "")
		return
	}
	c.ok("token accepted: this machine is %q", dev.Name)
	if st, err := api.ServerTime(ctx); err == nil {
		if skew := time.Since(st); skew > maxClockSkew || skew < -maxClockSkew {
			c.warn(fmt.Sprintf("this machine's clock differs from the server's by about %s", skew.Round(time.Second).Abs()),
				"turn on automatic date and time in the system settings (also needed for authenticator codes)")
		} else {
			c.ok("clock agrees with the server")
		}
	}
	cv, cok := selfupdate.ParseVersion(version.Version)
	sv, sok := selfupdate.ParseVersion(h.Version)
	switch {
	case !cok || !sok:
		c.ok("versions: claudeoff %s, server %s", version.Version, h.Version)
	case selfupdate.Compare(cv, sv) < 0:
		c.warn(fmt.Sprintf("this claudeoff (%s) is older than the server (%s)", version.Version, h.Version), "update it: claudeoff update")
	case selfupdate.Compare(cv, sv) > 0:
		c.warn(fmt.Sprintf("the server (%s) is older than this claudeoff (%s)", h.Version, version.Version), "update the server: run the installer again on it (see the Machines page)")
	default:
		c.ok("versions match (%s)", version.Version)
	}
}

func doctorHook(ctx context.Context, c *check, fix bool) {
	p, err := settingsPath("")
	if err != nil {
		c.warn("cannot find Claude Code's settings: "+err.Error(), "")
		return
	}
	on, err := claudecfg.Installed(p)
	switch {
	case err != nil:
		c.warn(err.Error(), "fix the settings file by hand")
	case on:
		c.ok("automatic push hook installed")
	case fix && c.ui.Confirm("Push sessions back to the server automatically when you exit Claude Code? (adds a hook to "+p+", with a backup)"):
		if err := cmdHook(ctx, c.ui, []string{"install"}); err != nil {
			c.fail(err.Error(), "")
		}
	default:
		c.warn("the automatic push hook is not installed", "`claudeoff doctor --fix` or `claudeoff hook install` makes `cloff`/resume sessions push themselves when they end")
	}
}

func doctorAlias(ctx context.Context, c *check, fix bool) {
	exe, err := primaryExe()
	if err != nil {
		return
	}
	state, err := selfupdate.CheckAlias(exe)
	switch {
	case err != nil:
		return
	case state == selfupdate.AliasOurs:
		c.ok("short command `%s` installed", selfupdate.AliasName)
	case state == selfupdate.AliasForeign:
		c.warn("another program called "+selfupdate.AliasName+" is in the way", "use `claudeoff` instead of the short command")
	case fix || os.Getenv("CLAUDEOFF_ASSUME_YES") != "":
		if err := cmdAlias(ctx, c.ui, []string{"install"}); err != nil {
			c.warn(err.Error(), "")
		}
	default:
		c.warn("the short command `"+selfupdate.AliasName+"` is missing or old", "claudeoff alias install")
	}
}
