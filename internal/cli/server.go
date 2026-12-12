package cli

import (
	"errors"
	"io"
	"net"
	"os"

	"github.com/spf13/cobra"
)

func RsandServer(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand-server", "Bridge an SSH session to the rsand daemon")
	stdio := root.Flags().Bool("stdio", false, "carry control calls between stdin/stdout and the daemon")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		if !*stdio {
			return cmd.Usage()
		}
		return bridge(os.Stdin, stdout)
	}
	return execute(root, args, stdout, stderr)
}

func bridge(in io.Reader, out io.Writer) error {
	conn, err := net.Dial("unix", socketPath())
	if err != nil {
		return errors.New("can't reach the rsand daemon: is rsand-serverd running?")
	}
	defer func() { _ = conn.Close() }()
	go func() {
		_, _ = io.Copy(conn, in)
		_ = conn.(*net.UnixConn).CloseWrite()
	}()
	_, err = io.Copy(out, conn)
	return err
}
