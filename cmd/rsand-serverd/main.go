package main

import (
	"os"

	"github.com/JeronimoMendes/rsand/internal/cli"
)

func main() {
	os.Exit(cli.RsandServerd(os.Args[1:], os.Stdout, os.Stderr))
}
