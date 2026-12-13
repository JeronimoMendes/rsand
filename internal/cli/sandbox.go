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
	"github.com/JeronimoMendes/rsand/internal/config"
	"github.com/JeronimoMendes/rsand/protocol"
)

type connectFunc func(*cobra.Command) (*client.Client, error)

// requestTTL is the TTL to ask the Server for: --ttl, else the Server's ttl
// in rsand.yaml, else empty for the Server's default.
func requestTTL(flag time.Duration, serverConfig func() (config.Server, error)) (string, error) {
	if flag == 0 {
		srv, err := serverConfig()
		if err != nil {
			return "", err
		}
		flag = srv.TTL
	}
	if flag == 0 {
		return "", nil
	}
	return flag.String(), nil
}

func reportClamp(out io.Writer, limits protocol.Limits, requested string) {
	ttl, err1 := time.ParseDuration(requested)
	limit, err2 := time.ParseDuration(limits.MaxTTL)
	if err1 == nil && err2 == nil && ttl > limit {
		_, _ = fmt.Fprintf(out, "TTL clamped to %s.\n", limits.MaxTTL)
	}
}

func untilExpiry(s protocol.Sandbox) time.Duration {
	d := time.Until(s.ExpiresAt)
	if d < time.Minute {
		return d.Round(time.Second)
	}
	return d.Round(time.Minute)
}

func createCmd(connect connectFunc, attach attachFunc, serverConfig func() (config.Server, error), configuration func() (config.Config, error)) *cobra.Command {
	var params protocol.SandboxCreateParams
	var detach bool
	var ttl time.Duration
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
			if params.From == "" && !cmd.Flags().Changed("template") && !cmd.Flags().Changed("image") {
				cfg, err := configuration()
				if err != nil {
					return err
				}
				params.Template = cfg.Template
			}
			var err error
			if params.TTL, err = requestTTL(ttl, serverConfig); err != nil {
				return err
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
			reportClamp(out, c.Hello.Limits, params.TTL)
			_, _ = fmt.Fprintf(out, "Created %s, expires in %s.\n", s.Name, untilExpiry(s))
			if detach {
				return nil
			}
			_ = c.Close()
			return attach(cmd, true, newSessionArgs(s.Name, args)...)
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "create the Sandbox without attaching to it")
	cmd.Flags().StringVar(&params.Name, "name", "", "name the Sandbox instead of letting the Server pick")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "how long the Sandbox lives, clamped to the Server's maximum (default: the Server's)")
	cmd.Flags().StringVar(&params.Image, "image", "", "start from this image instead of the Server's Base Image")
	cmd.Flags().StringVar(&params.Template, "template", "", "start from this Template")
	cmd.Flags().StringVar(&params.From, "from", "", "Fork this Sandbox")
	cmd.MarkFlagsMutuallyExclusive("template", "image")
	cmd.Flags().IntVar(&params.CPU, "cpu", 0, "CPUs for the Sandbox (default: the Server's cap)")
	cmd.Flags().StringVar(&params.Memory, "memory", "", "memory for the Sandbox, e.g. 4g (default: the Server's cap)")
	return cmd
}

func extendCmd(connect connectFunc, serverConfig func() (config.Server, error)) *cobra.Command {
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "extend [sandbox]",
		Short: "Set a Sandbox's Expiry to now + TTL",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := protocol.SandboxExtendParams{}
			var err error
			if params.TTL, err = requestTTL(ttl, serverConfig); err != nil {
				return err
			}
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if params.Name, err = chooseSandbox(cmd, c, args); err != nil {
				return err
			}
			s, err := c.ExtendSandbox(cmd.Context(), params)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			reportClamp(out, c.Hello.Limits, params.TTL)
			_, _ = fmt.Fprintf(out, "Extended %s, expires in %s.\n", s.Name, untilExpiry(s))
			return nil
		},
	}
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "the new TTL from now, clamped to the Server's maximum (default: the Server's)")
	return cmd
}

func killCmd(connect connectFunc) *cobra.Command {
	var template string
	cmd := &cobra.Command{
		Use:   "kill [sandbox]",
		Short: "Destroy a Sandbox or delete a Template",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("template") && len(args) != 0 {
				return errors.New("name either a Sandbox or a Template, not both")
			}
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if cmd.Flags().Changed("template") {
				if err := c.DeleteTemplate(cmd.Context(), template); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted Template %s.\n", template)
				return nil
			}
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
	cmd.Flags().StringVar(&template, "template", "", "delete this Template instead of a Sandbox")
	return cmd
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
