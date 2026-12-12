package cli

import (
	"errors"
	"fmt"
	"io"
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

func createCmd(connect connectFunc, serverConfig func() (config.Server, error)) *cobra.Command {
	var params protocol.SandboxCreateParams
	var detach bool
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Sandbox",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !detach {
				return errors.New("attaching isn't supported yet: pass --detach")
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
			return nil
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "create the Sandbox without attaching to it")
	cmd.Flags().StringVar(&params.Name, "name", "", "name the Sandbox instead of letting the Server pick")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "how long the Sandbox lives, clamped to the Server's maximum (default: the Server's)")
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
			if params.Name, err = pickSandbox(cmd, c, args); err != nil {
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

// pickSandbox is the named Sandbox, else the caller's only one.
func pickSandbox(cmd *cobra.Command, c *client.Client, args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	sandboxes, err := c.ListSandboxes(cmd.Context())
	if err != nil {
		return "", err
	}
	switch len(sandboxes) {
	case 0:
		return "", errors.New("you have no Sandboxes")
	case 1:
		return sandboxes[0].Name, nil
	}
	names := make([]string, len(sandboxes))
	for i, s := range sandboxes {
		names[i] = s.Name
	}
	return "", fmt.Errorf("you have several Sandboxes, name one: %s", strings.Join(names, ", "))
}

func killCmd(connect connectFunc) *cobra.Command {
	return &cobra.Command{
		Use:   "kill <sandbox>",
		Short: "Destroy a Sandbox",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if err := c.KillSandbox(cmd.Context(), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Killed %s.\n", args[0])
			return nil
		},
	}
}
