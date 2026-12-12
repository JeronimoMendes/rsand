package cli

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/transport"
)

func forwardCmd(serverTransport func() (transport.Transport, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "forward <sandbox> <port | local:remote>",
		Short: "Forward a Sandbox port to localhost",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			local, remote, err := parsePorts(args[1])
			if err != nil {
				return err
			}
			t, err := serverTransport()
			if err != nil {
				return err
			}
			c, err := client.Connect(cmd.Context(), t)
			if err != nil {
				return err
			}
			_, err = c.GetSandbox(cmd.Context(), name)
			_ = c.Close()
			if err != nil {
				return err
			}
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(local)))
			if err != nil {
				return err
			}
			defer func() { _ = ln.Close() }()
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Forwarding localhost:%d to port %d in %s.\n", local, remote, name)
			return client.Forward(cmd.Context(), t, ln, name, remote, func(err error) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "rsand: forward: %v\n", err)
			})
		},
	}
}

func parsePorts(s string) (local, remote int, err error) {
	l, r, ok := strings.Cut(s, ":")
	if !ok {
		r = l
	}
	local, lerr := strconv.Atoi(l)
	remote, rerr := strconv.Atoi(r)
	if lerr != nil || rerr != nil || local < 1 || local > 65535 || remote < 1 || remote > 65535 {
		return 0, 0, fmt.Errorf("%q is not a port or local:remote ports", s)
	}
	return local, remote, nil
}
