package main

import (
	"os"

	"github.com/ewijaya/xteink-cli/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}
