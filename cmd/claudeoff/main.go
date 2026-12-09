package main

import (
	"os"

	"github.com/varadig/claudeoff/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], cli.NewStdUI()))
}
