//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

const cpUTF8 = 65001

// setupConsole: the Windows console is not UTF-8 by default (e.g. code page 852), so Hungarian accented
// output and typed directory names would be garbled. We switch to UTF-8 for the run and restore afterwards,
// because the code page belongs to the console window, not to the process.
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

// enableANSI turns on ANSI color codes on the legacy Windows console (conhost); if that fails, we print without colors.
func enableANSI(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
