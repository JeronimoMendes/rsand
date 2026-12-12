package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/config"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func Rsand(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand", "Remote Sandboxes for coding Agents")
	var server string
	root.PersistentFlags().StringVar(&server, "server", "", "the Server to use (an rsand.yaml or ~/.ssh/config alias)")

	resolve := func() (config.Config, transport.Transport, error) {
		cfg, err := loadConfig()
		if err != nil {
			return cfg, nil, err
		}
		srv, err := cfg.Server(server)
		if err != nil {
			return cfg, nil, err
		}
		return cfg, transport.SSH(srv.Host), nil
	}
	serverTransport := func() (transport.Transport, error) {
		_, t, err := resolve()
		return t, err
	}
	connect := func(cmd *cobra.Command) (*client.Client, error) {
		t, err := serverTransport()
		if err != nil {
			return nil, err
		}
		return client.Connect(cmd.Context(), t)
	}
	attach := func(cmd *cobra.Command, tty bool, args ...string) error {
		cfg, t, err := resolve()
		if err != nil {
			return err
		}
		c := t.Attach(cmd.Context(), tty, args...)
		if tty {
			return runAttached(c, cfg.DetachKey, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}
		c.Stdout, c.Stderr = cmd.OutOrStdout(), cmd.ErrOrStderr()
		return c.Run()
	}

	root.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List your Sandboxes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			sandboxes, err := c.ListSandboxes(cmd.Context())
			if err != nil {
				return err
			}
			if len(sandboxes) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No Sandboxes.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSTATUS\tEXPIRES IN\tSESSIONS")
			for _, s := range sandboxes {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Name, s.Status, time.Until(s.ExpiresAt).Round(time.Minute), sessionSummary(s.Sessions))
			}
			return w.Flush()
		},
	})
	root.AddCommand(createCmd(connect, attach), killCmd(connect), attachCmd(connect, attach), forwardCmd(serverTransport))
	return execute(root, args, stdout, stderr)
}

func sessionSummary(sessions []protocol.Session) string {
	parts := make([]string, len(sessions))
	for i, s := range sessions {
		parts[i] = fmt.Sprintf("%s (%d attached)", s.Name, s.Attached)
	}
	return strings.Join(parts, ", ")
}
