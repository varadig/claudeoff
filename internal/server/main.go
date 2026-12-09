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

const usage = `claudeoffd — claudeoff szerver (csak helyi hálózat)

Használat:
  claudeoffd [serve] [--config F] [--data D] [--listen CÍM]   szerver indítása
  claudeoffd device add <név> [--data D]                     új gép, token kiírása
  claudeoffd device revoke <név> [--data D]                  gép tokenjének visszavonása
  claudeoffd device list [--data D]                          gépek listája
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
	case "version":
		fmt.Fprintln(stdout, "claudeoffd", version.Version)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "hiba:", err)
		return 1
	}
	return 0
}

// loadFlags processes the shared --config / --data / --listen flags.
// Precedence: flag > env > config file > default.
func loadFlags(name string, args []string) (Config, *flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	cfgPath := fs.String("config", "", "konfigfájl (alap: "+DefaultConfigPath+", ha létezik)")
	data := fs.String("data", "", "data könyvtár")
	listen := fs.String("listen", "", "listen cím, pl. 192.168.1.110:7777")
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

	srv := api.New(st, log, api.Options{MaxUploadBytes: c.MaxUploadMB << 20, MaxUnpackedSize: c.MaxUnpackedMB << 20})
	dash, err := web.New(st, log, filepath.Join(c.DataDir, "downloads"))
	if err != nil {
		return err
	}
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
	log.Info("claudeoffd indul", "version", version.Version, "listen", ln.Addr().String(), "data", c.DataDir)
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("leállás")
	shCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := hs.Shutdown(shCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func device(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("hiányzó alparancs: device add|revoke|list")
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
			return errors.New("hiányzó gépnév: claudeoffd device add <név>")
		}
		d, token, err := st.AddDevice(ctx, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Gép felvéve: %s (id %d)\n\nA token csak most látható, a szerver nem tárolja. A gépen futtasd:\n\n  claudeoff login http://cod.lan %s\n", d.Name, d.ID, token)
	case "revoke":
		if name == "" {
			return errors.New("hiányzó gépnév: claudeoffd device revoke <név>")
		}
		if err := st.RevokeDevice(ctx, name); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "A(z) %s gép tokenje visszavonva.\n", name)
	case "list":
		ds, err := st.Devices(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NÉV\tOS\tFELVÉVE\tUTOLJÁRA\tÁLLAPOT")
		for _, d := range ds {
			seen, state := "-", "aktív"
			if d.LastSeenAt != nil {
				seen = d.LastSeenAt.Local().Format("2006-01-02 15:04")
			}
			if d.RevokedAt != nil {
				state = "visszavonva " + d.RevokedAt.Local().Format("2006-01-02")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.Name, d.OS+"/"+d.Arch, d.CreatedAt.Local().Format("2006-01-02"), seen, state)
		}
		return tw.Flush()
	default:
		return fmt.Errorf("ismeretlen alparancs: device %s", sub)
	}
	return nil
}
