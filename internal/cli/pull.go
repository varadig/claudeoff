package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/warning"
)

const maxUnpacked = 8 << 30

type pullOpts struct {
	id      string
	latest  bool
	project string
	into    string
	resume  bool
	force   bool
	yes     bool
}

func cmdPull(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("pull", ui)
	var o pullOpts
	fs.BoolVar(&o.latest, "latest", false, "a legutóbbi (várakozó) handoff")
	fs.StringVar(&o.project, "project", "", "projekt kulcs, vagy . = az aktuális mappa projektje")
	fs.StringVar(&o.into, "into", "", "célmappa (a projekt helyi mappája)")
	fs.BoolVar(&o.resume, "resume", false, "utána indítsa a claude --resume-ot")
	fs.BoolVar(&o.force, "force", false, "eltérő helyi session felülírása (.bak mentés után)")
	fs.BoolVar(&o.yes, "yes", false, "ne kérdezzen")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		o.id = fs.Arg(0)
	}
	return pull(ctx, ui, o)
}

// cmdResume = pull --latest --project . --resume
func cmdResume(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("resume", ui)
	o := pullOpts{latest: true, project: ".", resume: true}
	fs.StringVar(&o.into, "into", "", "célmappa")
	fs.BoolVar(&o.force, "force", false, "eltérő helyi session felülírása (.bak mentés után)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return pull(ctx, ui, o)
}

// reorder moves the positional argument (handoff id) behind the flags, so that both
// `pull <id> --resume` and `pull --resume <id>` work.
func reorder(args []string) []string {
	var flags, pos []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else if len(flags) > 0 && needsValue(flags[len(flags)-1]) {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func needsValue(flag string) bool {
	f := strings.TrimLeft(flag, "-")
	return !strings.Contains(f, "=") && (f == "project" || f == "into")
}

func pull(ctx context.Context, ui *UI, o pullOpts) error {
	cfg, api, err := connect()
	if err != nil {
		return err
	}
	home, err := session.ClaudeHome()
	if err != nil {
		return err
	}
	wd, _ := os.Getwd()
	var wdGit gitinfo.Info
	if wd != "" {
		wdGit, _ = gitinfo.Collect(ctx, wd)
	}
	if o.project == "." {
		o.project = wdGit.ProjectKey
	}

	h, err := selectHandoff(ctx, ui, api, o)
	if err != nil {
		return err
	}
	ui.Printf("%s %s\n", ui.c(cBold, "Handoff:"), clipRunes(orDash(h.Title), 70))
	ui.Printf("  %s · %s · %s gépről · mikori állapot: %s\n", short(h.ID), h.Project.DisplayName, h.Device, fmtTimePtr(h.SessionLastTS))
	if !h.BundleAvailable {
		return fmt.Errorf("ennek a handoffnak a csomagja már törölve van a szerverről (megőrzési idő)")
	}

	// Of the warnings recorded on the source machine, those about the code still matter here.
	var srcWarn []warning.Warning
	for _, w := range h.Warnings {
		switch w.Code {
		case warning.NoGit, warning.NoGitHubRemote, warning.DirtyTree, warning.Unpushed, warning.SessionActive:
			srcWarn = append(srcWarn, w)
		}
	}
	if len(srcWarn) > 0 {
		ui.Printf("\n%s", ui.c(cBold, "A forrásgépen feltöltéskor:"))
		ui.Warnings(srcWarn)
	}

	target, err := resolveTarget(ctx, ui, cfg, h, o, wd, wdGit)
	if err != nil {
		return err
	}
	ui.Printf("  célmappa: %s\n", ui.c(cBold, target))
	gitAdvice(ctx, ui, h, target)
	if local, err := session.LocalClaudeVersion(ctx); err == nil {
		if w := warning.Version(h.ClaudeVersion, local); w != nil {
			ui.Warnings([]warning.Warning{*w})
		}
	}

	// Download, sha256 check.
	tmp, err := os.CreateTemp("", "claudeoff-pull-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	ui.Printf("Letöltés (%s)… ", humanBytes(h.BundleSize))
	hasher := sha256.New()
	hdrSHA, err := api.Download(ctx, h.ID, io.MultiWriter(tmp, hasher))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		ui.Printf("\n")
		return err
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if got != h.BundleSHA256 || (hdrSHA != "" && hdrSHA != got) {
		ui.Printf("\n")
		return fmt.Errorf("sérült letöltés: az sha256 nem egyezik (várt %s, kapott %s)", short(h.BundleSHA256), short(got))
	}
	ui.Printf("%s\n", ui.c(cGreen, "kész, sha256 rendben"))

	staging, err := os.MkdirTemp("", "claudeoff-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	f, err := os.Open(tmp.Name())
	if err != nil {
		return err
	}
	ex, err := bundle.Extract(f, h.SessionID, staging, maxUnpacked)
	f.Close()
	if err != nil {
		return err
	}

	// The session goes into the project directory of the target's own (symlink-resolved) path.
	pdir := filepath.Join(session.ProjectsDir(home), session.EncodeCwd(target))
	if existing, err := session.Find(home, h.SessionID); err == nil {
		if existing.ProjectDir != pdir {
			ui.Printf("%s ez a session helyben egy másik projektmappában is megvan: %s\n", ui.c(cYellow, "!"), existing.ProjectDir)
		} else if act := session.DetectActivity(home, existing, time.Now()); act.Active && act.PID != 0 {
			return fmt.Errorf("a session épp fut ezen a gépen (%s); előbb lépj ki belőle", act.Reason)
		}
	}
	sum, _ := session.SummarizeFile(session.File{ID: h.SessionID, JSONL: ex.JSONL})
	mapper := session.NewPathMapper([]string{h.Cwd, sum.Cwd, sum.RelocatedCwd}, target, runtime.GOOS == "windows")
	res, err := bundle.Install(ex, bundle.InstallOptions{ClaudeHome: home, ProjectDir: pdir, SessionID: h.SessionID,
		Mapper: mapper, Force: o.force, Now: time.Now()})
	if errors.Is(err, bundle.ErrConflict) {
		return fmt.Errorf("%w:\n  %s\n  Valószínűleg ezen a gépen is folytattad. Felülírás (a helyi változat .bak-ba kerül): --force", err, res.JSONL)
	}
	if err != nil {
		return err
	}
	switch {
	case res.Unchanged:
		ui.Printf("%s A session már naprakész volt ezen a gépen.\n", ui.c(cGreen, "✓"))
	default:
		ui.Printf("%s Session elhelyezve: %s (%d sor útvonala átírva)\n", ui.c(cGreen, "✓"), res.JSONL, res.RewrittenLines)
	}
	for _, b := range res.Backups {
		ui.Printf("  mentés: %s\n", b)
	}
	if res.HistoryFiles > 0 {
		ui.Printf("  rewind-adatok: %d fájl\n", res.HistoryFiles)
	}
	if err := api.Pickup(ctx, h.ID, target); err != nil {
		ui.Printf("%s az átvétel rögzítése a szerveren nem sikerült: %v\n", ui.c(cYellow, "!"), err)
	}

	command := "claude --resume " + h.SessionID
	if !o.resume {
		ui.Printf("\nFolytatás: cd %s && %s\n", quotePath(target), ui.c(cCyan, command))
		return nil
	}
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		ui.Printf("\nA claude nincs a PATH-on. Indítsd kézzel:\n  cd %s && %s\n", quotePath(target), command)
		return nil
	}
	ui.Printf("\n%s %s\n\n", ui.c(cBold, "Indítás:"), command)
	cmd := exec.CommandContext(ctx, claudeBin, "--resume", h.SessionID)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = target, os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// selectHandoff: id (full or a prefix of at least 4 characters), --latest, or interactive choice.
func selectHandoff(ctx context.Context, ui *UI, api *client.API, o pullOpts) (protocol.Handoff, error) {
	if session.ValidID(o.id) {
		return api.Get(ctx, strings.ToLower(o.id))
	}
	l, err := api.List(ctx, client.ListParams{Project: o.project, Limit: 200})
	if err != nil {
		return protocol.Handoff{}, err
	}
	if o.id != "" {
		if len(o.id) < 4 {
			return protocol.Handoff{}, fmt.Errorf("a handoff id előtag legalább 4 karakter legyen")
		}
		var hits []protocol.Handoff
		for _, h := range l.Handoffs {
			if strings.HasPrefix(h.ID, strings.ToLower(o.id)) {
				hits = append(hits, h)
			}
		}
		switch len(hits) {
		case 0:
			return protocol.Handoff{}, fmt.Errorf("nincs %q kezdetű handoff", o.id)
		case 1:
			return api.Get(ctx, hits[0].ID)
		}
		return protocol.Handoff{}, fmt.Errorf("a(z) %q előtag több handoffra is illik; adj meg hosszabbat", o.id)
	}
	var live []protocol.Handoff
	for _, h := range l.Handoffs {
		if h.Status == protocol.StatusWaiting || h.Status == protocol.StatusPicked {
			live = append(live, h)
		}
	}
	if len(live) == 0 {
		if o.project != "" {
			return protocol.Handoff{}, fmt.Errorf("nincs átvehető handoff ehhez a projekthez (%s)", o.project)
		}
		return protocol.Handoff{}, fmt.Errorf("nincs átvehető handoff")
	}
	if o.latest || len(live) == 1 {
		return api.Get(ctx, live[0].ID)
	}
	if !ui.Interactive {
		return protocol.Handoff{}, fmt.Errorf("több handoff is van: add meg az id-t, vagy használd a --latest kapcsolót")
	}
	now := time.Now()
	ui.Printf("Átvehető handoffok:\n")
	for i, h := range live {
		if i == 9 {
			break
		}
		ui.Printf("  %d) %s  %-14s %-10s %s\n", i+1, short(h.ID), clipRunes(h.Project.DisplayName, 14), h.Device+",", clipRunes(orDash(h.Title), 50)+" "+ui.c(cDim, ago(h.CreatedAt, now)))
	}
	ui.Printf("Melyiket veszed át? [1] ")
	line, _ := ui.line()
	line = strings.TrimSpace(line)
	n := 1
	if line != "" {
		if n, err = strconv.Atoi(line); err != nil || n < 1 || n > len(live) || n > 9 {
			return protocol.Handoff{}, errAborted
		}
	}
	return api.Get(ctx, live[n-1].ID)
}

// resolveTarget picks the target directory: --into > [paths] map > the current repo if it is the same
// project > the source machine's directory if it is the same project here > ask.
func resolveTarget(ctx context.Context, ui *UI, cfg client.Config, h protocol.Handoff, o pullOpts, wd string, wdGit gitinfo.Info) (string, error) {
	check := func(p string) (string, error) {
		abs, err := filepath.Abs(expandHome(p))
		if err != nil {
			return "", err
		}
		if !isDir(abs) {
			return "", fmt.Errorf("a célmappa nem létezik: %s (előbb klónozd: git clone …)", abs)
		}
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			abs = real
		}
		return abs, nil
	}
	if o.into != "" {
		return check(o.into)
	}
	if p, ok := cfg.Paths[h.Project.Key]; ok {
		return check(p)
	}
	if wdGit.IsRepo && wdGit.ProjectKey == h.Project.Key {
		return check(wdGit.Root)
	}
	if isDir(h.Cwd) {
		if g, err := gitinfo.Collect(ctx, h.Cwd); err == nil && g.ProjectKey == h.Project.Key {
			return check(h.Cwd)
		}
	}
	if !ui.Interactive || o.yes {
		return "", fmt.Errorf("nem tudom, hol van itt a(z) %s projekt. Add meg: --into <mappa>, vagy egyszer: claudeoff map %s <mappa>", h.Project.Key, h.Project.Key)
	}
	ui.Printf("Hol van ezen a gépen a(z) %s projekt? Mappa: ", ui.c(cBold, h.Project.DisplayName))
	line, _ := ui.line()
	t, err := check(strings.TrimSpace(line))
	if err != nil {
		return "", err
	}
	if ui.Confirm("Megjegyezzem ezt a mappát a projekthez?") {
		if err := saveMapping(h.Project.Key, t); err != nil {
			ui.Printf("%s nem sikerült menteni: %v\n", ui.c(cYellow, "!"), err)
		}
	}
	return t, nil
}

// gitAdvice compares the target directory's git state with the handoff; it only suggests, never runs anything.
func gitAdvice(ctx context.Context, ui *UI, h protocol.Handoff, target string) {
	g, err := gitinfo.Collect(ctx, target)
	if err != nil || !g.IsRepo {
		ui.Printf("%s a célmappa nem git repó; a kódot neked kell átvinni.\n", ui.c(cYellow, "!"))
		return
	}
	var tips []string
	if h.Git.Branch != "" && g.Branch != h.Git.Branch {
		tips = append(tips, fmt.Sprintf("A session a(z) %q ágon készült, itt %q van: git fetch && git switch %s && git pull", h.Git.Branch, orDash(g.Branch), h.Git.Branch))
	}
	if c := h.Git.Commit; c != "" && c != g.Commit {
		switch {
		case !gitinfo.HasCommit(ctx, target, c):
			tips = append(tips, fmt.Sprintf("A forrásgép commitja (%s) itt még nincs meg: git fetch && git pull", short(c)))
		case g.Commit != "" && gitinfo.IsAncestor(ctx, target, g.Commit, c):
			tips = append(tips, fmt.Sprintf("Ez a mappa a forrásgép állapota (%s) mögött van: git pull", short(c)))
		}
	}
	if g.Dirty() {
		tips = append(tips, fmt.Sprintf("Itt is van %d commitolatlan változás; ütközhet a forrásgép munkájával.", g.DirtyCount))
	}
	if len(tips) == 0 {
		ui.Printf("%s a célmappa kódja egyezik a forrásgép állapotával (%s @ %s)\n", ui.c(cGreen, "✓"), g.Branch, short(g.Commit))
		return
	}
	ui.Printf("%s\n", ui.c(cBold+cYellow, "Git a célmappában:"))
	for _, t := range tips {
		ui.Printf("  %s %s\n", ui.c(cYellow, "→"), t)
	}
}

func cmdMap(ui *UI, args []string) error {
	if len(args) != 2 {
		return errors.New("használat: claudeoff map <projekt-kulcs> <helyi-mappa>   (a kulcs: claudeoff list)")
	}
	abs, err := filepath.Abs(expandHome(args[1]))
	if err != nil {
		return err
	}
	if !isDir(abs) {
		return fmt.Errorf("a mappa nem létezik: %s", abs)
	}
	if err := saveMapping(args[0], abs); err != nil {
		return err
	}
	ui.Printf("%s %s → %s\n", ui.c(cGreen, "✓"), args[0], abs)
	return nil
}

func saveMapping(key, dir string) error {
	path, err := client.ConfigPath()
	if err != nil {
		return err
	}
	c, err := client.LoadConfig(path)
	if err != nil && !errors.Is(err, client.ErrNoConfig) {
		return err
	}
	if c.Paths == nil {
		c.Paths = map[string]string{}
	}
	c.Paths[key] = dir
	return c.Save(path)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

func quotePath(p string) string {
	if strings.ContainsAny(p, " '\"") {
		return strconv.Quote(p)
	}
	return p
}

func fmtTimePtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return fmtTime(*t) + " (" + ago(*t, time.Now()) + ")"
}
