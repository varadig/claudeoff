package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/varadig/claudeoff/internal/selfupdate"
	"github.com/varadig/claudeoff/internal/version"
)

// EnvUpdateAPI points the updater at another GitHub-compatible release API (a mirror, GitHub Enterprise,
// or a local test server). Plain http is accepted only for localhost.
const EnvUpdateAPI = "CLAUDEOFF_UPDATE_API"

func cmdUpdate(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("update", ui)
	check := fs.Bool("check", false, "only report whether a newer release exists")
	pre := fs.Bool("pre", false, "consider pre-releases too")
	tag := fs.String("version", "", "install this release tag (e.g. v0.2.0), also an older one")
	force := fs.Bool("force", false, "reinstall even if this build is current or newer")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	u := &selfupdate.Updater{API: os.Getenv(EnvUpdateAPI), Exe: exe}

	var rel selfupdate.Release
	if *tag != "" {
		rel, err = u.ByTag(ctx, *tag)
	} else {
		rel, err = u.Latest(ctx, *pre)
	}
	if err != nil {
		return err
	}
	state := selfupdate.Relate(version.Version, rel.Tag)
	ui.Printf("Installed: %s\nRelease:   %s%s\n", version.Version, rel.Tag, map[bool]string{true: " (pre-release)"}[rel.Prerelease])

	if *check {
		switch state {
		case selfupdate.UpdateAvailable:
			ui.Printf("%s An update is available: run `claudeoff update`.\n", ui.c(cYellow, "↑"))
		case selfupdate.UpToDate:
			ui.Printf("%s You are up to date.\n", ui.c(cGreen, "✓"))
		case selfupdate.Newer:
			ui.Printf("This build is newer than the release.\n")
		default:
			ui.Printf("This is a development build without a version number.\n")
		}
		return nil
	}
	explicit := *tag != ""
	switch {
	case state == selfupdate.UpToDate && !*force:
		ui.Printf("%s Already up to date.\n", ui.c(cGreen, "✓"))
		return nil
	case state == selfupdate.Newer && !*force && !explicit:
		ui.Printf("This build is newer than the latest release (a development build?). Use --force to install %s anyway.\n", rel.Tag)
		return nil
	case state == selfupdate.Unknown && !*force:
		return errors.New("this build has no version number (a development build); use --force to replace it with " + rel.Tag)
	}
	if err := u.Install(ctx, rel, func(s string) { ui.Printf("  %s\n", s) }); err != nil {
		return err
	}
	ui.Printf("%s Updated to %s. The previous binary is kept as %s.old\n", ui.c(cGreen, "✓"), rel.Tag, exe)
	return nil
}
