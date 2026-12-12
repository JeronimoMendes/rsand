package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/JeronimoMendes/rsand/internal/version"
)

func Run(name string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		_, _ = fmt.Fprintf(stdout, "%s %s\n", name, version.Version)
		return 0
	}
	fs.Usage()
	return 2
}
