package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/warning"
)

func cmdPush(ctx context.Context, ui *UI, args []string) error {
	fs := newFlags("push", ui)
	sessionID := fs.String("session", "", "session id (default: the latest session of the directory)")
	latest := fs.Bool("latest", false, "the latest session without asking")
	dir := fs.String("dir", "", "project directory (default: the current one)")
	note := fs.String("note", "", "a note for the handoff")
	withHistory := fs.Bool("with-history", false, "also send the rewind data (~/.claude/file-history)")
	yes := fs.Bool("yes", false, "do not ask even when there are warnings")
	afterExit := fs.Bool("after-exit", false, "used by the SessionEnd hook: wait until Claude Code has exited, then push")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_, api, err := connect()
	if err != nil {
		return err
	}
	home, err := session.ClaudeHome()
	if err != nil {
		return err
	}
	projectDir := *dir
	if projectDir == "" {
		if projectDir, err = os.Getwd(); err != nil {
			return err
		}
	}
	if projectDir, err = filepath.Abs(projectDir); err != nil {
		return err
	}

	f, err := pickSession(ui, home, projectDir, *sessionID, *latest || *yes)
	if err != nil {
		return err
	}
	sum, err := session.SummarizeFile(f)
	if err != nil {
		return err
	}
	// For a session given with --session, its own cwd is the project, if it exists here.
	if *sessionID != "" && *dir == "" {
		if pc := sum.ProjectCwd(); pc != "" && isDir(pc) {
			projectDir = pc
		}
	}

	ui.Printf("%s %s\n", ui.c(cBold, "Session:"), clipRunes(orDash(sum.Title), 70))
	ui.Printf("  id %s · %d messages · state as of: %s (%s)\n", f.ID, sum.MsgCount,
		fmtTime(sum.LastTS), ago(sum.LastTS, time.Now()))
	ui.Printf("  project: %s\n", projectDir)
	ui.contextLine(sum.ContextTokens, sum.JustCompacted, true)

	git, err := gitinfo.Collect(ctx, projectDir)
	if err != nil {
		return err
	}
	ws := warning.FromGit(git)
	var act session.Activity
	if *afterExit {
		// The session file is final once Claude Code is gone; a recent modification is then expected, not a warning.
		if !waitForExit(ctx, home, f.ID, 90*time.Second) {
			return fmt.Errorf("the Claude Code process still has this session open after 90s, not pushing")
		}
	} else {
		act = session.DetectActivity(home, f, time.Now())
	}
	if act.Active {
		ws = append(ws, warning.Active(act.Reason))
	}
	ui.Warnings(ws)
	if len(ws) > 0 && !*yes {
		if !ui.Interactive {
			return fmt.Errorf("there are warnings; in non-interactive mode continue with --yes")
		}
		if !ui.Confirm("Upload anyway?") {
			return errAborted
		}
	}

	opt := bundle.Options{}
	if *withHistory {
		if h := filepath.Join(home, "file-history", f.ID); isDir(h) {
			opt.HistoryDir = h
		} else {
			ui.Printf("%s no rewind data for this session, skipped\n", ui.c(cDim, "·"))
		}
	}
	tmp, sha, size, err := writeBundle(f, opt)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)

	meta := protocol.HandoffMeta{
		SessionID: f.ID, Cwd: projectDir, OS: runtime.GOOS, Arch: runtime.GOARCH,
		SessionFirstTS: sum.FirstTS, SessionLastTS: sum.LastTS, ClaudeVersion: sum.ClaudeVersion,
		Title: sum.Title, FirstPrompt: sum.FirstPrompt, LastUserMsg: sum.LastUserMsg,
		LastAssistantMsg: sum.LastAssistantMsg, MsgCount: sum.MsgCount, ContextTokens: sum.ContextTokens, Git: git, Warnings: ws,
		Note: *note, HasHistory: opt.HistoryDir != "", BundleSHA256: sha, BundleSize: size,
	}
	ui.Printf("Uploading (%s)… ", humanBytes(size))
	res, err := api.Push(ctx, meta, tmp)
	if err != nil {
		ui.Printf("\n")
		return err
	}
	ui.Printf("%s\n", ui.c(cGreen, "done"))
	ui.Printf("%s Handoff: %s", ui.c(cGreen, "✓"), ui.c(cBold, res.ID))
	if len(res.Superseded) > 0 {
		ui.Printf(" (superseded %d earlier version(s))", len(res.Superseded))
	}
	ui.Printf("\n  Continue on another machine: %s\n", ui.c(cCyan, "claudeoff resume"))
	return nil
}

// pickSession: the project directory's latest session; if there are several recent ones, the user can choose interactively.
func pickSession(ui *UI, home, projectDir, id string, latest bool) (session.File, error) {
	if id != "" {
		return session.Find(home, id)
	}
	pdir, err := session.ProjectDirFor(home, projectDir)
	if err != nil {
		return session.File{}, err
	}
	files, err := session.List(pdir)
	if err != nil {
		return session.File{}, err
	}
	if len(files) == 0 {
		return session.File{}, fmt.Errorf("no Claude Code session for this directory (%s)", pdir)
	}
	// "Recent": modified within 24 hours of the latest one.
	var recent []session.File
	for _, f := range files {
		if files[0].ModTime.Sub(f.ModTime) < 24*time.Hour && len(recent) < 9 {
			recent = append(recent, f)
		}
	}
	if latest || len(recent) == 1 || !ui.Interactive {
		return files[0], nil
	}
	ui.Printf("There are several recent sessions in this project:\n")
	for i, f := range recent {
		s, _ := session.SummarizeFile(f)
		ui.Printf("  %d) %s  %s  %s\n", i+1, ui.c(cDim, ago(f.ModTime, time.Now())), short(f.ID), clipRunes(orDash(s.Title), 60))
	}
	ui.Printf("Which one should I upload? [1] ")
	line, _ := ui.line()
	line = strings.TrimSpace(line)
	if line == "" {
		return recent[0], nil
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 || n > len(recent) {
		return session.File{}, errAborted
	}
	return recent[n-1], nil
}

// writeBundle writes the bundle to a temp file while computing its sha256.
func writeBundle(f session.File, opt bundle.Options) (path, sha string, size int64, err error) {
	tmp, err := os.CreateTemp("", "claudeoff-*.tar.gz")
	if err != nil {
		return "", "", 0, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(tmp, h)}
	err = bundle.Write(cw, f, opt)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", "", 0, err
	}
	return tmp.Name(), hex.EncodeToString(h.Sum(nil)), cw.n, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func orDash(s string) string {
	if s == "" {
		return "(untitled)"
	}
	return s
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
