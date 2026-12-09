//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

// startDetached runs the command in its own session, with output going to logPath, so it keeps running
// after the parent (and the terminal Claude Code was started from) is gone.
func startDetached(exe string, args []string, logPath string) error {
	log, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
