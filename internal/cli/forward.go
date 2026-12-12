package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func forwardCmd(serverTransport func() (transport.Transport, error)) *cobra.Command {
	var service string
	cmd := &cobra.Command{
		Use:   "forward [sandbox] [port | local:remote]",
		Short: "Forward Sandbox ports to localhost (all published services if no port is given)",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("service") && service == "" {
				return errors.New("--service needs a name")
			}
			var local, remote int
			if len(args) == 2 || (len(args) == 1 && looksLikePort(args[0])) {
				value := args[len(args)-1]
				var err error
				local, remote, err = parsePorts(value)
				if err != nil {
					return err
				}
				if service != "" && strings.Contains(value, ":") {
					return errors.New("with --service, specify only a local port")
				}
				args = args[:len(args)-1]
			}
			t, err := serverTransport()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := client.Connect(ctx, t)
			if err != nil {
				return err
			}
			forwards, err := planForwards(cmd, c, args, local, remote, service)
			_ = c.Close()
			if err != nil {
				return err
			}
			return serveForwards(cmd, t, forwards)
		},
	}
	cmd.Flags().StringVar(&service, "service", "", "forward a published service (optional local port)")
	return cmd
}

func looksLikePort(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil || strings.Contains(s, ":")
}

type portForward struct {
	local  int
	target protocol.DialParams
}

func planForwards(cmd *cobra.Command, c *client.Client, args []string, local, remote int, service string) ([]portForward, error) {
	ctx := cmd.Context()
	name, err := chooseSandbox(cmd, c, args)
	if err != nil {
		return nil, err
	}
	if service == "" && remote != 0 {
		if _, err := c.GetSandbox(ctx, name); err != nil {
			return nil, err
		}
		return []portForward{{local, protocol.DialParams{Sandbox: name, Port: remote}}}, nil
	}
	services, err := c.ListServices(ctx, name)
	if err != nil {
		return nil, err
	}
	if service != "" {
		for _, s := range services {
			if s.Name == service && len(s.Ports) > 0 {
				if local == 0 {
					local = s.Ports[0]
				}
				return []portForward{{local, protocol.DialParams{Sandbox: name, Service: service}}}, nil
			}
		}
		return nil, protocol.NewError(protocol.ErrNotFound, "no published service named "+service+" in "+name)
	}
	seen := map[int]bool{}
	var forwards []portForward
	for _, s := range services {
		for _, port := range s.Ports {
			if !seen[port] {
				seen[port] = true
				forwards = append(forwards, portForward{port, protocol.DialParams{Sandbox: name, Port: port}})
			}
		}
	}
	return forwards, nil
}

func serveForwards(cmd *cobra.Command, t transport.Transport, forwards []portForward) error {
	if len(forwards) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No published services.")
		return nil
	}
	var listeners []net.Listener
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	for _, f := range forwards {
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.local)))
		if err != nil {
			return err
		}
		listeners = append(listeners, ln)
	}

	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	var mu sync.Mutex
	onError := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "rsand: forward: %v\n", err)
	}
	errs := make(chan error, len(listeners))
	for i, f := range forwards {
		label := fmt.Sprintf("port %d", f.target.Port)
		if f.target.Service != "" {
			label = "service " + f.target.Service
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Forwarding localhost:%d to %s in %s.\n", f.local, label, f.target.Sandbox)
		go func() { errs <- client.Forward(ctx, t, listeners[i], f.target, onError) }()
	}
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		return ctx.Err()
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
