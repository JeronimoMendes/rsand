package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"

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

	configuration := sync.OnceValues(loadConfig)
	resolve := func() (config.Server, config.DetachKey, error) {
		cfg, err := configuration()
		if err != nil {
			return config.Server{}, config.DetachKey{}, err
		}
		srv, err := cfg.Server(server)
		return srv, cfg.DetachKey, err
	}
	serverConfig := func() (config.Server, error) {
		srv, _, err := resolve()
		return srv, err
	}
	serverTransport := func() (transport.Transport, error) {
		srv, err := serverConfig()
		if err != nil {
			return nil, err
		}
		return transport.SSH(srv.Host), nil
	}
	connect := func(cmd *cobra.Command) (*client.Client, error) {
		t, err := serverTransport()
		if err != nil {
			return nil, err
		}
		return client.Connect(cmd.Context(), t)
	}
	attach := func(cmd *cobra.Command, tty bool, args ...string) error {
		srv, key, err := resolve()
		if err != nil {
			return err
		}
		c := transport.SSH(srv.Host).Attach(cmd.Context(), tty, args...)
		if tty {
			return runAttached(c, key, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}
		c.Stdout, c.Stderr = cmd.OutOrStdout(), cmd.ErrOrStderr()
		return c.Run()
	}

	var templates bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List your Sandboxes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if templates {
				return listTemplates(cmd, c)
			}
			sandboxes, err := c.ListSandboxes(cmd.Context())
			if err != nil {
				return err
			}
			if len(sandboxes) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No Sandboxes.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSTATUS\tEXPIRES IN\tSESSIONS\tSIZE (BYTES)")
			for _, s := range sandboxes {
				size := "-"
				if s.Size > 0 {
					size = strconv.FormatInt(s.Size, 10)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Name, s.Status, untilExpiry(s), sessionSummary(s.Sessions), size)
			}
			return w.Flush()
		},
	}
	list.Flags().BoolVar(&templates, "templates", false, "list shared Templates instead of Sandboxes")
	root.AddCommand(list, createCmd(connect, attach, serverConfig, configuration), killCmd(connect), saveCmd(connect), attachCmd(connect, attach), execCmd(serverTransport), extendCmd(connect, serverConfig), forwardCmd(serverTransport), profileCmd(connect, configuration))
	return execute(root, args, stdout, stderr)
}

func sessionSummary(sessions []protocol.Session) string {
	parts := make([]string, len(sessions))
	for i, s := range sessions {
		parts[i] = fmt.Sprintf("%s (%d attached)", s.Name, s.Attached)
	}
	return strings.Join(parts, ", ")
}
