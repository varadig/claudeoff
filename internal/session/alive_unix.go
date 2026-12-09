//go:build !windows

package session

import (
	"errors"
	"syscall"
)

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	// EPERM: exists, just another user's process.
	return err == nil || errors.Is(err, syscall.EPERM)
}
