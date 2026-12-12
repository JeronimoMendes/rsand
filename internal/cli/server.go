package cli

import (
	"errors"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/JeronimoMendes/rsand/internal/stream"
)

func RsandServer(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand-server", "Bridge an SSH session to the rsand daemon")
	stdio := root.Flags().Bool("stdio", false, "carry control calls between stdin/stdout and the daemon")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		if !*stdio {
			return cmd.Usage()
		}
		conn, err := dial()
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		go func() {
			_, _ = io.Copy(conn, os.Stdin)
			_ = conn.CloseWrite()
		}()
		_, err = io.Copy(stdout, conn)
		return err
	}

	var history bool
	attach := &cobra.Command{
		Use:   "attach <sandbox> [<session> | -- <cmd>...]",
		Short: "Carry a Session's terminal between this SSH session and the daemon",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := stream.AttachParams{Sandbox: args[0], History: history, Term: os.Getenv("TERM")}
			switch dash := cmd.ArgsLenAtDash(); {
			case dash == 1:
				p.Command = args[1:]
			case dash < 0 && len(args) == 2:
				p.Session = args[1]
			case len(args) > 1:
				return errors.New("want <sandbox> [<session> | -- <cmd>...]")
			}
			return bridgeAttach(p, stdout)
		},
	}
	attach.Flags().BoolVar(&history, "history", false, "print the Session's scrollback instead of attaching")
	root.AddCommand(attach)
	return execute(root, args, stdout, stderr)
}

func dial() (*net.UnixConn, error) {
	conn, err := net.Dial("unix", socketPath())
	if err != nil {
		return nil, errors.New("can't reach the rsand daemon: is rsand-serverd running?")
	}
	return conn.(*net.UnixConn), nil
}

// bridgeAttach carries the SSH session's terminal to a Session.
func bridgeAttach(p stream.AttachParams, stdout io.Writer) error {
	conn, err := dial()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	fd := int(os.Stdin.Fd())
	tty := term.IsTerminal(fd)
	if tty {
		if cols, rows, err := term.GetSize(fd); err == nil {
			p.Size = stream.Size{Rows: uint16(rows), Cols: uint16(cols)}
		}
	}
	_, out, err := stream.Open(conn, p)
	if err != nil {
		return err
	}
	if !p.History {
		if tty {
			// sshd's terminal is cooked: it would echo, buffer lines and turn ^C into SIGINT.
			old, err := term.MakeRaw(fd)
			if err != nil {
				return err
			}
			defer func() { _ = term.Restore(fd, old) }()
		}
		in := stream.NewInput(conn)
		if tty {
			winch := make(chan os.Signal, 1)
			signal.Notify(winch, syscall.SIGWINCH)
			defer signal.Stop(winch)
			go func() {
				for range winch {
					if cols, rows, err := term.GetSize(fd); err == nil {
						_ = in.Resize(stream.Size{Rows: uint16(rows), Cols: uint16(cols)})
					}
				}
			}()
		}
		go func() {
			_, _ = io.Copy(in, os.Stdin)
			_ = conn.CloseWrite()
		}()
	}
	_, err = io.Copy(stdout, out)
	return err
}
