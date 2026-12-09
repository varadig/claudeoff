//go:build !windows

package server

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// checkDataOwner megakadályozza, hogy root-ként futtatott parancs (pl. device add) root
// tulajdonú WAL/SHM fájlokat hozzon létre a szolgáltatás data könyvtárában, amitől a
// claudeoff userrel futó szerver utána nem tudna írni.
func checkDataOwner(dataDir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	st, err := os.Stat(dataDir)
	if err != nil {
		return nil // még nem létezik: az Open hozza létre
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid == 0 {
		return nil
	}
	name := strconv.Itoa(int(sys.Uid))
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	return fmt.Errorf("a %s a(z) %s user tulajdona; root-ként ne írj bele, futtasd így: sudo -u %s claudeoffd device <alparancs>", dataDir, name, name)
}
