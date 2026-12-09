//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

const cpUTF8 = 65001

// setupConsole: a Windows konzol alapból nem UTF-8 (pl. 852-es kódlap), ezért a magyar ékezetes
// kimenet és a beírt mappanevek torzulnának. A futás idejére UTF-8-ra állítjuk, utána visszaállítjuk,
// mert a kódlap a konzolablakhoz tartozik, nem a folyamathoz.
func setupConsole() (restore func()) {
	out, _ := windows.GetConsoleOutputCP()
	in, _ := windows.GetConsoleCP()
	windows.SetConsoleOutputCP(cpUTF8)
	windows.SetConsoleCP(cpUTF8)
	return func() {
		if out != 0 {
			windows.SetConsoleOutputCP(out)
		}
		if in != 0 {
			windows.SetConsoleCP(in)
		}
	}
}

// enableANSI a régi Windows konzolon (conhost) bekapcsolja az ANSI színkódokat; ha nem megy, színek nélkül írunk.
func enableANSI(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
