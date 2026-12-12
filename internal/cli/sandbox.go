package cli

import (
	"errors"
	"fmt"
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
	return cmd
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
