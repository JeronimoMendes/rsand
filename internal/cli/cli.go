// Package cli holds the command trees of rsand, rsand-server and rsand-serverd.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/config"
	"github.com/JeronimoMendes/rsand/internal/install"
	"github.com/JeronimoMendes/rsand/internal/version"
)

func socketPath() string {
	if s := os.Getenv("RSAND_SOCKET"); s != "" {
		return s
	}
	return install.Socket
}

func loadConfig() (config.Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return config.Config{}, err
	}
	wd, err := os.Getwd()
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(home, wd)
}

func newRoot(name, short string) *cobra.Command {
	root := &cobra.Command{
		Use:           name,
		Short:         short,
		Version:       version.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	return root
}

func execute(root *cobra.Command, args []string, stdout, stderr io.Writer) int {
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		if code, ok := errors.AsType[execStatus](err); ok {
			return int(code)
		}
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", root.Name(), err)
		return 1
	}
	return 0
}
