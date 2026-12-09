package main

import (
	"os"

	"github.com/varadig/claudeoff/internal/server"
)

func main() {
	os.Exit(server.Main(os.Args[1:], os.Stdout, os.Stderr))
}
