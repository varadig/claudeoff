//go:build !windows

package session

import (
	"errors"
	"syscall"
)

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	// EPERM: létezik, csak más user folyamata.
	return err == nil || errors.Is(err, syscall.EPERM)
}
