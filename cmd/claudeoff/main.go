package main

import (
	"fmt"
	"os"

	"github.com/varadig/claudeoff/internal/version"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("claudeoff", version.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "claudeoff", version.Version, "— a parancsok a 3. fázisban készülnek el.")
	os.Exit(2)
}
