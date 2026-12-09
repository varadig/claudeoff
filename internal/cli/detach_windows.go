//go:build windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
	createBreakawayJob    = 0x01000000
)

// startDetached runs the command detached from the console, in its own process group and, if the job
// allows it, outside Claude Code's job object, so it survives the parent exiting. Output goes to logPath.
func startDetached(exe string, args []string, logPath string) error {
	log, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := exec.Command(exe, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		return cmd, cmd.Start()
	}
	// Breaking away fails if the parent's job does not permit it; then settle for the weaker detach.
	cmd, err := start(createNewProcessGroup | detachedProcess | createBreakawayJob)
	if err != nil {
		cmd, err = start(createNewProcessGroup | detachedProcess)
	}
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}
