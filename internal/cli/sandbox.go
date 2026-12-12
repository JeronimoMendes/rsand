package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/protocol"
)

type connectFunc func(*cobra.Command) (*client.Client, error)

func createCmd(connect connectFunc, attach attachFunc) *cobra.Command {
	var params protocol.SandboxCreateParams
	var detach bool
	cmd := &cobra.Command{
		Use:   "create [-- <cmd>...]",
		Short: "Create a Sandbox and attach to a Session in it",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				return errors.New("put the Session's command after --, e.g. rsand create -- claude")
			}
			if detach && len(args) > 0 {
				return errors.New("--detach starts no Session: drop -- <cmd>")
			}
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			out := cmd.OutOrStdout()
			s, err := c.CreateSandbox(cmd.Context(), params, func(p protocol.SandboxProgress) {
				if p.Message != "" {
					_, _ = fmt.Fprintf(out, "%s %s: %s\n", p.Status, p.Name, p.Message)
					return
				}
				_, _ = fmt.Fprintf(out, "%s %s\n", p.Status, p.Name)
			})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "Created %s, expires in %s.\n", s.Name, time.Until(s.ExpiresAt).Round(time.Minute))
			if detach {
				return nil
			}
			_ = c.Close()
			return attach(cmd, true, newSessionArgs(s.Name, args)...)
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "create the Sandbox without attaching to it")
	cmd.Flags().StringVar(&params.Name, "name", "", "name the Sandbox instead of letting the Server pick")
	cmd.Flags().StringVar(&params.Image, "image", "", "start from this image instead of the Server's Base Image")
	cmd.Flags().IntVar(&params.CPU, "cpu", 0, "CPUs for the Sandbox (default: the Server's cap)")
	cmd.Flags().StringVar(&params.Memory, "memory", "", "memory for the Sandbox, e.g. 4g (default: the Server's cap)")
	return cmd
}

func killCmd(connect connectFunc) *cobra.Command {
	return &cobra.Command{
		Use:   "kill [sandbox]",
		Short: "Destroy a Sandbox",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			name, err := chooseSandbox(cmd, c, args)
			if err != nil {
				return err
			}
			if err := c.KillSandbox(cmd.Context(), name); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Killed %s.\n", name)
			return nil
		},
	}
}

// chooseSandbox returns the Sandbox named in args, else the User's only
// Sandbox, else one picked on a TTY.
func chooseSandbox(cmd *cobra.Command, c *client.Client, args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	sandboxes, err := c.ListSandboxes(cmd.Context())
	if err != nil {
		return "", err
	}
	names := make([]string, len(sandboxes))
	for i, s := range sandboxes {
		names[i] = s.Name
	}
	switch {
	case len(names) == 0:
		return "", errors.New("you have no Sandboxes")
	case len(names) == 1:
		return names[0], nil
	case !isTerminal(cmd.InOrStdin()) || !isTerminal(cmd.ErrOrStderr()):
		return "", fmt.Errorf("you have %d Sandboxes, name one: %s", len(names), strings.Join(names, ", "))
	}
	return pick(cmd.InOrStdin(), cmd.ErrOrStderr(), "Sandbox", names)
}

func pick(in io.Reader, out io.Writer, what string, names []string) (string, error) {
	for i, n := range names {
		_, _ = fmt.Fprintf(out, "%d) %s\n", i+1, n)
	}
	r := bufio.NewReader(in)
	for {
		_, _ = fmt.Fprintf(out, "%s [1-%d]: ", what, len(names))
		line, err := r.ReadString('\n')
		line = strings.TrimSpace(line)
		if i, convErr := strconv.Atoi(line); convErr == nil && i >= 1 && i <= len(names) {
			return names[i-1], nil
		}
		if slices.Contains(names, line) {
			return line, nil
		}
		if err != nil {
			return "", fmt.Errorf("no %s chosen", what)
		}
	}
}

func isTerminal(f any) bool {
	file, ok := f.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
