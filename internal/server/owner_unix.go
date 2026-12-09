//go:build !windows

package server

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// checkDataOwner prevents a command run as root (e.g. device add) from creating root-owned
// WAL/SHM files in the service's data directory, after which the server running as the
// claudeoff user could no longer write.
func checkDataOwner(dataDir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	st, err := os.Stat(dataDir)
	if err != nil {
		return nil // does not exist yet: Open will create it
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid == 0 {
		return nil
	}
	name := strconv.Itoa(int(sys.Uid))
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	return fmt.Errorf("%s is owned by user %s; do not write to it as root, run: sudo -u %s claudeoffd device <subcommand>", dataDir, name, name)
}
