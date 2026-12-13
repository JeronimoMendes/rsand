package cli

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/JeronimoMendes/rsand/internal/splice"
	"github.com/JeronimoMendes/rsand/internal/stream"
)

func bridgeAttachCmd(stdout io.Writer) *cobra.Command {
	var history bool
	cmd := &cobra.Command{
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
			case dash != -1 || len(args) > 1:
				return errors.New("want <sandbox> [<session> | -- <cmd>...]")
			}
			return bridgeAttach(p, stdout)
		},
	}
	cmd.Flags().BoolVar(&history, "history", false, "print the Session's scrollback instead of attaching")
	return cmd
}

func bridgeAttach(p stream.AttachParams, stdout io.Writer) error {
	conn, err := daemonConn()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	fd := int(os.Stdin.Fd())
	tty := !p.History && term.IsTerminal(fd)
	if tty {
		if cols, rows, err := term.GetSize(fd); err == nil {
			p.Size = stream.Size{Rows: uint16(rows), Cols: uint16(cols)}
		}
	}
	_, out, err := stream.Open(conn, p)
	if err != nil {
		return err
	}
	if p.History {
		_, err := io.Copy(stdout, out)
		return err
	}
	in := stream.NewInput(conn)
	if tty {
		// sshd's terminal is cooked: it would echo, buffer lines and turn ^C into SIGINT.
		old, err := term.MakeRaw(fd)
		if err != nil {
			return err
		}
		defer func() { _ = term.Restore(fd, old) }()
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, syscall.SIGWINCH)
		defer func() {
			signal.Stop(winch)
			close(winch)
		}()
		go func() {
			for range winch {
				if cols, rows, err := term.GetSize(fd); err == nil {
					_ = in.Resize(stream.Size{Rows: uint16(rows), Cols: uint16(cols)})
				}
			}
		}()
	}
	return splice.Splice(stdioStream{os.Stdin, stdout}, framedAttach{daemonStream{out, conn}, in})
}

type framedAttach struct {
	daemonStream
	input *stream.Input
}

func (s framedAttach) Write(p []byte) (int, error) { return s.input.Write(p) }
