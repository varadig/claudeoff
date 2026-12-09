package server

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/varadig/claudeoff/internal/api"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/version"
	"github.com/varadig/claudeoff/internal/web"
)

const usage = `claudeoffd — claudeoff server (local network only)

Usage:
  claudeoffd [serve] [--config F] [--data D] [--listen ADDR]   start the server
  claudeoffd device add <name> [--data D]                      add a machine, print its token
  claudeoffd device revoke <name> [--data D]                   revoke a machine's token
  claudeoffd device list [--data D]                            list the machines
  claudeoffd enroll open [--ttl 10m] [--count 1]               let machines register themselves (setup script / claudeoff enroll)
  claudeoffd enroll close|status
  claudeoffd totp setup [--reset] [--light] | status | disable          two-factor codes for registering machines (and the dashboard login)
  claudeoffd dashboard setup-url | passwd [--user NAME] | status | reset    the dashboard user name and password (chosen on first visit; plus a code if totp is set up)
  claudeoffd version
`

// Main is the claudeoffd entry point; the return value is the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args, stderr)
	case "device":
		err = device(args, stdout)
	case "enroll":
		err = enroll(args, stdout)
	case "totp":
		err = totpCmd(args, stdout, os.Stdin)
	case "dashboard":
		err = dashboardCmd(args, stdout, os.Stdin)
	case "version":
		fmt.Fprintln(stdout, "claudeoffd", version.Version)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// loadFlags processes the shared --config / --data / --listen flags.
// Precedence: flag > env > config file > default.
func loadFlags(name string, args []string) (Config, *flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file (default: "+DefaultConfigPath+", if it exists)")
	data := fs.String("data", "", "data directory")
	listen := fs.String("listen", "", "listen address, e.g. 192.168.1.10:7777")
	if err := fs.Parse(args); err != nil {
		return Config{}, fs, err
	}
	path, explicit := *cfgPath, *cfgPath != ""
	if !explicit {
		if v := os.Getenv("CLAUDEOFF_CONFIG"); v != "" {
			path, explicit = v, true
		} else {
			path = DefaultConfigPath
		}
	}
	c, err := LoadConfig(path, explicit)
	if err != nil {
		return c, fs, err
	}
	c.applyEnv()
	if *data != "" {
		c.DataDir = *data
	}
	if *listen != "" {
		c.Listen = *listen
	}
	return c, fs, nil
}

func serve(args []string, stderr io.Writer) error {
	c, _, err := loadFlags("serve", args)
	if err != nil {
		return err
	}
	if err := api.CheckListen(c.Listen); err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, c.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	srv := api.New(st, log, api.Options{MaxUploadBytes: c.MaxUploadMB << 20, MaxUnpackedSize: c.MaxUnpackedMB << 20, Enrollment: c.Enrollment})
	dash, err := web.New(st, log, filepath.Join(c.DataDir, "downloads"))
	if err != nil {
		return err
	}
	dash.SetEnrollmentMode(c.Enrollment)
	dash.SetRetentionDays(c.RetentionDays)
	if tok, err := st.SetupToken(ctx); err != nil {
		return err
	} else if tok != "" {
		log.Warn("the dashboard has no password yet: open this link to choose one", "url", SetupURL(c.Listen, tok))
	}
	go retentionLoop(ctx, st, log, c.RetentionDays)
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	hs := &http.Server{
		Handler:           srv.Handler(dash.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No ReadTimeout/WriteTimeout: a bundle of several hundred MB must get through slower Wi-Fi too.
	}
	log.Info("claudeoffd starting", "version", version.Version, "listen", ln.Addr().String(), "data", c.DataDir)
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := hs.Shutdown(shCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// retentionLoop deletes bundles older than retentionDays at startup and then once a day. Only the
// bundle files go; the handoff records stay, marked as expired on the dashboard.
func retentionLoop(ctx context.Context, st *store.Store, log *slog.Logger, retentionDays int) {
	run := func() {
		n, freed, err := st.PruneBlobs(ctx, time.Now().AddDate(0, 0, -retentionDays))
		switch {
		case err != nil:
			log.Error("retention", "err", err)
		case n > 0:
			log.Info("retention: old bundles deleted", "handoffs", n, "freed_mb", freed>>20, "older_than_days", retentionDays)
		}
	}
	run()
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func enroll(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: enroll open|close|status")
	}
	sub, rest := args[0], args[1:]
	ttl, count := 10*time.Minute, 1
	extra := flag.NewFlagSet("enroll", flag.ContinueOnError)
	extra.DurationVar(&ttl, "ttl", ttl, "how long the window stays open")
	extra.IntVar(&count, "count", count, "how many machines may register")
	// Shared flags (--config/--data/--listen) are parsed by loadFlags; split ours off first.
	var own, shared []string
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--ttl" || rest[i] == "--count" {
			if i+1 < len(rest) {
				own = append(own, rest[i], rest[i+1])
				i++
				continue
			}
		}
		shared = append(shared, rest[i])
	}
	if err := extra.Parse(own); err != nil {
		return err
	}
	c, _, err := loadFlags("enroll "+sub, shared)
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
	case "open":
		if c.Enrollment != "window" {
			fmt.Fprintf(stdout, "Note: server.toml has enrollment = %q, so the window has no effect.\n", c.Enrollment)
		}
		if err := st.OpenEnrollment(ctx, ttl, count); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Enrollment is open for %s, for %d machine(s). Run the setup script on the new machine now.\n", ttl, count)
	case "close":
		if err := st.CloseEnrollment(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Enrollment closed.")
	case "status":
		w, err := st.Enrollment(ctx)
		if err != nil {
			return err
		}
		if w.Open {
			fmt.Fprintf(stdout, "open until %s, %d slot(s) left (mode: %s)\n", w.ExpiresAt.Local().Format("15:04:05"), w.Remaining, c.Enrollment)
		} else {
			fmt.Fprintf(stdout, "closed (mode: %s)\n", c.Enrollment)
		}
	default:
		return fmt.Errorf("unknown subcommand: enroll %s", sub)
	}
	return nil
}

func device(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: device add|revoke|list")
	}
	sub, rest := args[0], args[1:]
	// The name may come before or after the flags.
	var name string
	if len(rest) > 0 && len(rest[0]) > 0 && rest[0][0] != '-' {
		name, rest = rest[0], rest[1:]
	}
	c, fs, err := loadFlags("device "+sub, rest)
	if err != nil {
		return err
	}
	if name == "" && fs.NArg() > 0 {
		name = fs.Arg(0)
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
	case "add":
		if name == "" {
			return errors.New("missing machine name: claudeoffd device add <name>")
		}
		d, token, err := st.AddDevice(ctx, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Machine added: %s (id %d)\n\nThe token is shown only now, the server does not store it. On the machine run:\n\n  claudeoff login http://<server> %s\n", d.Name, d.ID, token)
	case "revoke":
		if name == "" {
			return errors.New("missing machine name: claudeoffd device revoke <name>")
		}
		if err := st.RevokeDevice(ctx, name); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "The token of machine %s was revoked.\n", name)
	case "list":
		ds, err := st.Devices(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tOS\tADDED\tLAST SEEN\tSTATE")
		for _, d := range ds {
			seen, state := "-", "active"
			if d.LastSeenAt != nil {
				seen = d.LastSeenAt.Local().Format("2006-01-02 15:04")
			}
			if d.RevokedAt != nil {
				state = "revoked " + d.RevokedAt.Local().Format("2006-01-02")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.Name, d.OS+"/"+d.Arch, d.CreatedAt.Local().Format("2006-01-02"), seen, state)
		}
		return tw.Flush()
	default:
		return fmt.Errorf("unknown subcommand: device %s", sub)
	}
	return nil
}
