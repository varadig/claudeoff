package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/claudecfg"
	"github.com/varadig/claudeoff/internal/client"
	"github.com/varadig/claudeoff/internal/session"
)

const (
	// EnvResumeSession is set by `claudeoff resume`/`pull --resume` for the claude process it starts, so
	// the SessionEnd hook can tell that this session was taken over through claudeoff.
	EnvResumeSession = "CLAUDEOFF_RESUME_SESSION"
	// EnvNoAutoPush disables the automatic push on exit (e.g. for one run: CLAUDEOFF_NO_AUTOPUSH=1 claudeoff resume).
	EnvNoAutoPush = "CLAUDEOFF_NO_AUTOPUSH"
)

const hookUsage = `usage: claudeoff hook <install|uninstall|status> [--settings FILE]

  install     add a Claude Code SessionEnd hook to settings.json: when you exit a session that you
              took over with "claudeoff resume", it is pushed back automatically (in the background,
              after Claude Code has exited). Other sessions are never touched.
  uninstall   remove the hook again (other hooks stay)
  status      show whether the hook is installed and the last lines of its log

Default settings file: ~/.claude/settings.json (or $CLAUDE_CONFIG_DIR/settings.json).
`

func cmdHook(ctx context.Context, ui *UI, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(ui.Err, hookUsage)
		return errors.New("missing subcommand")
	}
	sub, rest := args[0], args[1:]
	if sub == "session-end" { // called by Claude Code itself
		return hookSessionEnd(ctx, os.Stdin, os.Environ())
	}
	fs := newFlags("hook "+sub, ui)
	settings := fs.String("settings", "", "settings.json to edit (default: the user-level one)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	path, err := settingsPath(*settings)
	if err != nil {
		return err
	}
	switch sub {
	case "install":
		command, warn := hookCommand()
		changed, err := claudecfg.Install(path, command, time.Now())
		if err != nil {
			return err
		}
		if !changed {
			ui.Printf("%s The hook is already installed in %s\n", ui.c(cGreen, "✓"), path)
			return nil
		}
		ui.Printf("%s Hook installed in %s\n  command: %s\n  A backup of the previous file was saved next to it.\n", ui.c(cGreen, "✓"), path, command)
		if warn != "" {
			ui.Printf("%s %s\n", ui.c(cYellow, "!"), warn)
		}
		ui.Printf("  From now on, exiting a session started with `claudeoff resume` pushes it back automatically.\n")
		ui.Printf("  Log: %s\n", hookLogPath())
	case "uninstall":
		changed, err := claudecfg.Remove(path, time.Now())
		if err != nil {
			return err
		}
		if changed {
			ui.Printf("%s Hook removed from %s\n", ui.c(cGreen, "✓"), path)
		} else {
			ui.Printf("There was no claudeoff hook in %s\n", path)
		}
	case "status":
		ok, err := claudecfg.Installed(path)
		if err != nil {
			return err
		}
		state := ui.c(cYellow, "not installed")
		if ok {
			state = ui.c(cGreen, "installed")
		}
		ui.Printf("Hook: %s (%s)\n", state, path)
		if tail := tailLines(hookLogPath(), 5); len(tail) > 0 {
			ui.Printf("Last log lines (%s):\n", hookLogPath())
			for _, l := range tail {
				ui.Printf("  %s\n", l)
			}
		}
	default:
		fmt.Fprint(ui.Err, hookUsage)
		return fmt.Errorf("unknown hook command: %s", sub)
	}
	return nil
}

func settingsPath(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	home, err := session.ClaudeHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "settings.json"), nil
}

// hookCommand is the command line Claude Code will run. The bare name is preferred (it is
// shell-independent and survives the binary being replaced); an absolute path is used only if
// claudeoff is not on the PATH.
func hookCommand() (command, warning string) {
	exe, err := primaryExe()
	if err != nil {
		return "claudeoff " + claudecfg.Marker, "could not determine the path of claudeoff; the hook assumes it is on the PATH"
	}
	onPath := false
	if p, err := exec.LookPath("claudeoff"); err == nil {
		if a, e1 := os.Stat(p); e1 == nil {
			if b, e2 := os.Stat(exe); e2 == nil && os.SameFile(a, b) {
				onPath = true
			}
		}
	}
	return buildHookCommand(exe, onPath)
}

func buildHookCommand(exe string, onPath bool) (command, warning string) {
	if onPath {
		return "claudeoff " + claudecfg.Marker, ""
	}
	exe = strings.ReplaceAll(exe, `\`, "/") // also accepted by cmd, bash and PowerShell on Windows
	if strings.ContainsAny(exe, " \t") {
		return `"` + exe + `" ` + claudecfg.Marker,
			"claudeoff is not on the PATH and its path contains spaces; if hooks run in PowerShell the quoted path may not start. Put claudeoff on the PATH and run `claudeoff hook install` again."
	}
	return exe + " " + claudecfg.Marker, "claudeoff is not on the PATH; the hook uses its absolute path, so reinstall the hook if you move the binary."
}

// hookInput is the JSON Claude Code sends to hooks on stdin (only the fields we use).
type hookInput struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Reason    string `json:"reason"`
}

// spawnDetached starts a process that outlives its parent; replaced in tests.
var spawnDetached = startDetached

// hookSessionEnd handles the SessionEnd event. It must return quickly and never fail loudly: Claude Code
// is exiting and kills slow hooks. The actual push runs as a detached background process.
func hookSessionEnd(ctx context.Context, stdin io.Reader, env []string) error {
	logf := func(format string, a ...any) { appendHookLog(fmt.Sprintf(format, a...)) }
	getenv := func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
				return v
			}
		}
		return ""
	}
	if getenv(EnvNoAutoPush) != "" {
		return nil
	}
	want := getenv(EnvResumeSession)
	if want == "" {
		return nil // not a session taken over through claudeoff
	}
	var in hookInput
	if err := json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&in); err != nil {
		logf("session end: unreadable hook input: %v", err)
		return nil
	}
	switch {
	case !session.ValidID(in.SessionID) || !session.ValidID(want):
		logf("session end: invalid session id in the hook input or in %s", EnvResumeSession)
		return nil
	case !strings.EqualFold(in.SessionID, want):
		logf("session end: %s is not the session taken over via claudeoff (%s), not pushing", short(in.SessionID), short(want))
		return nil
	case in.Reason == "clear":
		return nil // /clear ends the session but the user keeps working
	}
	exe, err := os.Executable()
	if err != nil {
		logf("session end: cannot find the claudeoff binary: %v", err)
		return nil
	}
	args := []string{"push", "--session", in.SessionID, "--yes", "--after-exit", "--note", "auto-pushed when the session ended"}
	if in.Cwd != "" {
		args = append(args, "--dir", in.Cwd)
	}
	if err := spawnDetached(exe, args, hookLogPath()); err != nil {
		logf("session end: could not start the background push: %v", err)
		return nil
	}
	logf("session end (%s): started a background push of %s", orDash(in.Reason), short(in.SessionID))
	return nil
}

// hookLogPath is next to the config file, because the background push has no terminal to print to.
func hookLogPath() string {
	if p, err := client.ConfigPath(); err == nil {
		return filepath.Join(filepath.Dir(p), "hook.log")
	}
	return filepath.Join(os.TempDir(), "claudeoff-hook.log")
}

const maxHookLog = 256 << 10

func appendHookLog(line string) {
	p := hookLogPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if st, err := os.Stat(p); err == nil && st.Size() > maxHookLog {
		_ = os.Remove(p) // keep it small; it is only a diagnostic aid
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}

func tailLines(path string, n int) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines
}

// resumeEnv is the environment for the claude process started by resume/pull --resume.
func resumeEnv(base []string, sessionID string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if !strings.HasPrefix(kv, EnvResumeSession+"=") {
			out = append(out, kv)
		}
	}
	return append(out, EnvResumeSession+"="+sessionID)
}

// waitForExit blocks until no live Claude Code process has the session open (or the timeout passes).
func waitForExit(ctx context.Context, claudeHome, sessionID string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for session.RunningPID(claudeHome, sessionID) != 0 {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
	return true
}
