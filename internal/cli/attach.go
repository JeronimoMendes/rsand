package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/JeronimoMendes/rsand/internal/config"
	"github.com/JeronimoMendes/rsand/protocol"
)

// attachFunc carries an attach stream with args to the Server: a terminal
// with tty, otherwise its output only.
type attachFunc func(cmd *cobra.Command, tty bool, args ...string) error

// newSessionArgs are the attach stream's args for a new Session running
// command, or a shell.
func newSessionArgs(sandbox string, command []string) []string {
	return append([]string{sandbox, "--"}, command...)
}

func attachCmd(connect connectFunc, attach attachFunc) *cobra.Command {
	var history bool
	cmd := &cobra.Command{
		Use:   "attach [sandbox] [-- <cmd>...]",
		Short: "Join a Sandbox's Session, or start a new one running <cmd>",
		RunE: func(cmd *cobra.Command, args []string) error {
			named, command, newSession := args, []string(nil), false
			if dash := cmd.ArgsLenAtDash(); dash >= 0 {
				named, command, newSession = args[:dash], args[dash:], true
			}
			if len(named) > 1 {
				return errors.New("want [sandbox] [-- <cmd>...]")
			}
			if newSession && history {
				return errors.New("--history reads an existing Session: drop -- <cmd>")
			}
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			ctx := cmd.Context()

			sandbox, err := chooseSandbox(cmd, c, named)
			if err != nil {
				return err
			}
			if newSession {
				_ = c.Close()
				return attach(cmd, true, newSessionArgs(sandbox, command)...)
			}

			sessions, err := c.ListSessions(ctx, sandbox)
			if err != nil {
				return err
			}
			_ = c.Close()
			if len(sessions) == 0 {
				if history {
					return fmt.Errorf("%s has no Sessions", sandbox)
				}
				return attach(cmd, true, newSessionArgs(sandbox, nil)...)
			}
			session, err := chooseSession(cmd, sessions)
			if err != nil {
				return err
			}
			if history {
				return attach(cmd, false, "--history", sandbox, session)
			}
			return attach(cmd, true, sandbox, session)
		},
	}
	cmd.Flags().BoolVar(&history, "history", false, "print the Session's scrollback instead of attaching")
	return cmd
}

// chooseSession returns the only Session, else one picked on a TTY.
func chooseSession(cmd *cobra.Command, sessions []protocol.Session) (string, error) {
	names := make([]string, len(sessions))
	for i, s := range sessions {
		names[i] = s.Name
	}
	if len(names) == 1 {
		return names[0], nil
	}
	if !isTerminal(cmd.InOrStdin()) || !isTerminal(cmd.ErrOrStderr()) {
		return "", fmt.Errorf("%d Sessions are running, start a new one or pick one on a terminal: %s", len(names), strings.Join(names, ", "))
	}
	return pick(cmd.InOrStdin(), cmd.ErrOrStderr(), "Session", names)
}

// runAttached runs c on a local terminal, so ssh learns the window size and
// its changes, and closes the stream when the user types key.
func runAttached(c *exec.Cmd, key config.DetachKey, stdout, stderr io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("attaching needs a terminal")
	}
	size, err := pty.GetsizeFull(os.Stdin)
	if err != nil {
		return err
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, old) }()
	ptmx, err := pty.StartWithSize(c, size)
	if err != nil {
		return err
	}
	defer func() { _ = ptmx.Close() }()

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer func() {
		signal.Stop(winch)
		close(winch)
	}()
	go func() {
		for range winch {
			_ = pty.InheritSize(os.Stdin, ptmx)
		}
	}()

	output := make(chan struct{})
	go func() {
		_, _ = io.Copy(stdout, ptmx)
		close(output)
	}()
	detached := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if i, _ := key.Find(buf[:n]); i >= 0 {
				_, _ = ptmx.Write(buf[:i])
				close(detached)
				_ = c.Process.Kill()
				return
			}
			if _, werr := ptmx.Write(buf[:n]); werr != nil || err != nil {
				return
			}
		}
	}()

	err = c.Wait()
	select {
	case <-output:
	case <-time.After(time.Second):
	}
	select {
	case <-detached:
		_, _ = fmt.Fprint(stderr, "\r\nDetached.\r\n")
		return nil
	default:
	}
	return err
}
