package cli

import (
	"fmt"
	"io"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/config"
	"github.com/JeronimoMendes/rsand/internal/transport"
)

func Rsand(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand", "Remote Sandboxes for coding Agents")
	var server string
	root.PersistentFlags().StringVar(&server, "server", "", "the Server to use (an rsand.yaml or ~/.ssh/config alias)")

	configuration := sync.OnceValues(loadConfig)
	serverConfig := func() (config.Server, error) {
		cfg, err := configuration()
		if err != nil {
			return config.Server{}, err
		}
		return cfg.Server(server)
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
			_, _ = fmt.Fprintln(w, "NAME\tSTATUS\tEXPIRES IN")
			for _, s := range sandboxes {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", s.Name, s.Status, untilExpiry(s))
			}
			return w.Flush()
		},
	}
	list.Flags().BoolVar(&templates, "templates", false, "list shared Templates instead of Sandboxes")
	root.AddCommand(list, createCmd(connect, serverConfig, configuration), killCmd(connect), saveCmd(connect), extendCmd(connect, serverConfig), forwardCmd(serverTransport))
	return execute(root, args, stdout, stderr)
}
