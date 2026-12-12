package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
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

			var sandbox string
			if len(named) == 1 {
				sandbox = named[0]
			} else {
				sandboxes, err := c.ListSandboxes(ctx)
				if err != nil {
					return err
				}
				names := make([]string, len(sandboxes))
				for i, s := range sandboxes {
					names[i] = s.Name
				}
				if sandbox, err = pick(cmd, "Sandbox", names); err != nil {
					return err
				}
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
			session, err := pick(cmd, "Session", sessionLabels(sessions))
			if err != nil {
				return err
			}
			session, _, _ = strings.Cut(session, " ")
			if history {
				return attach(cmd, false, "--history", sandbox, session)
			}
			return attach(cmd, true, sandbox, session)
		},
	}
	cmd.Flags().BoolVar(&history, "history", false, "print the Session's scrollback instead of attaching")
	return cmd
}

func sessionLabels(sessions []protocol.Session) []string {
	labels := make([]string, len(sessions))
	for i, s := range sessions {
		labels[i] = fmt.Sprintf("%s (%s, %d attached)", s.Name, s.Command, s.Attached)
		if s.Command == "" {
			labels[i] = fmt.Sprintf("%s (%d attached)", s.Name, s.Attached)
		}
	}
	return labels
}

// pick returns the only choice, or asks for one on the terminal.
func pick(cmd *cobra.Command, what string, choices []string) (string, error) {
	switch len(choices) {
	case 0:
		return "", fmt.Errorf("no %ss", what)
	case 1:
		return choices[0], nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("several %ss: name one", what)
	}
	out := cmd.ErrOrStderr()
	for i, c := range choices {
		_, _ = fmt.Fprintf(out, "%d) %s\n", i+1, c)
	}
	_, _ = fmt.Fprintf(out, "%s: ", what)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(choices) {
		return "", fmt.Errorf("no %s picked", what)
	}
	return choices[n-1], nil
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
	ptmx, err := pty.StartWithSize(c, size)
	if err != nil {
		return err
	}
	defer func() { _ = ptmx.Close() }()
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, old) }()

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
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
		_ = term.Restore(fd, old)
		_, _ = fmt.Fprintln(stderr, "\r\nDetached.")
		return nil
	default:
	}
	return err
}
