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

func createCmd(connect connectFunc) *cobra.Command {
	var params protocol.SandboxCreateParams
	var detach bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Sandbox",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !detach {
				return errors.New("attaching isn't supported yet: pass --detach")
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
			return nil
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
