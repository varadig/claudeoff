//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableANSI a régi Windows konzolon (conhost) bekapcsolja az ANSI színkódokat; ha nem megy, színek nélkül írunk.
func enableANSI(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
