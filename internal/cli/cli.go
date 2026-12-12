// Package cli holds the command trees of rsand, rsand-server and rsand-serverd.
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/version"
)

const defaultSocket = "/run/rsand/rsand.sock"

func socketPath() string {
	if s := os.Getenv("RSAND_SOCKET"); s != "" {
		return s
	}
	return defaultSocket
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
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", root.Name(), err)
		return 1
	}
	return 0
}
