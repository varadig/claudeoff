package main

import (
	"fmt"
	"os"

	"github.com/varadig/claudeoff/internal/version"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("claudeoffd", version.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "claudeoffd", version.Version, "— a szerver a 2. fázisban készül el.")
	os.Exit(2)
}
