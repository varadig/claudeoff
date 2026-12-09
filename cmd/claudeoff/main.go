package main

import (
	"os"

	"github.com/varadig/claudeoff/internal/cli"
)

func main() {
	restore := cli.SetupConsole()
	code := cli.Main(os.Args[1:], cli.NewStdUI())
	restore()
	os.Exit(code)
}
