package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/JeronimoMendes/rsand/internal/install"
)

func installCmd(stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Set up this Ubuntu/Debian Host as an rsand Server",
		Long:  "Run as root with the rsand-serverd binary next to rsand-server.",
		Args:  cobra.NoArgs,
	}
	opts := install.Options{Out: stdout}
	cmd.Flags().StringVar(&opts.XFSSize, "xfs-size", "", `if the data directory lacks reflinks, back it with a loop-mounted XFS file of this size (e.g. 100G), or "no"`)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if _, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ); err == nil {
			opts.Prompt = prompt(bufio.NewReader(os.Stdin), stdout)
		}
		return install.Run(cmd.Context(), opts)
	}
	return cmd
}

func prompt(in *bufio.Reader, out io.Writer) func(question, def string) (string, error) {
	return func(question, def string) (string, error) {
		_, _ = fmt.Fprintf(out, "%s [%s]: ", question, def)
		answer, err := in.ReadString('\n')
		if err != nil {
			return "", err
		}
		if answer = strings.TrimSpace(answer); answer != "" {
			return answer, nil
		}
		return def, nil
	}
}
