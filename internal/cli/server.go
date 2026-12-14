package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/install"
	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/internal/registrycache"
	"github.com/JeronimoMendes/rsand/internal/splice"
	"github.com/JeronimoMendes/rsand/protocol"
)

func RsandServer(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand-server", "Bridge an SSH session to the rsand daemon")
	stdio := root.Flags().Bool("stdio", false, "carry control calls between stdin/stdout and the daemon")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		if !*stdio {
			return cmd.Usage()
		}
		local := stdioStream{os.Stdin, stdout}
		conn, err := daemonConn()
		if protocol.CodeOf(err) == protocol.ErrForbidden {
			return jsonrpc.Serve(cmd.Context(), local, func(context.Context, string, json.RawMessage) (any, error) {
				return nil, err
			})
		}
		if err != nil {
			return err
		}
		return splice.Splice(local, conn)
	}
	root.AddCommand(installCmd(stdout), &cobra.Command{
		Use:    "registry-proxy",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return registrycache.Serve(ctx)
		},
	})
	var service string
	dialCmd := &cobra.Command{
		Use:   "dial <sandbox> <port | --service name>",
		Short: "Carry raw bytes between stdin/stdout and a port in a Sandbox",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := protocol.DialParams{Sandbox: args[0], Service: service}
			if cmd.Flags().Changed("service") {
				if len(args) != 1 || service == "" {
					return errors.New("specify either a port or a service name")
				}
			} else {
				if len(args) != 2 {
					return errors.New("specify either a port or a service name")
				}
				port, err := strconv.Atoi(args[1])
				if err != nil {
					return errors.New("the port must be a number")
				}
				p.Port = port
			}
			return dial(stdioStream{os.Stdin, stdout}, p)
		},
	}
	dialCmd.Flags().StringVar(&service, "service", "", "dial a published service")
	root.AddCommand(dialCmd, bridgeAttachCmd(stdout), bridgeExecCmd(), bridgeProfilePushCmd())
	return execute(root, args, stdout, stderr)
}

func daemonConn() (*net.UnixConn, error) {
	path := socketPath()
	conn, err := net.Dial("unix", path)
	if errors.Is(err, fs.ErrPermission) {
		group := install.Group
		if fi, err := os.Stat(path); err == nil {
			if g, err := user.LookupGroupId(strconv.Itoa(int(fi.Sys().(*syscall.Stat_t).Gid))); err == nil {
				group = g.Name
			}
		}
		return nil, protocol.NewError(protocol.ErrForbidden, "not in the "+group+" group on this Server")
	}
	if err != nil {
		return nil, errors.New("can't reach the rsand daemon: is rsand-serverd running?")
	}
	return conn.(*net.UnixConn), nil
}

type stdioStream struct {
	io.Reader
	io.Writer
}

func (stdioStream) Close() error { return nil }

func dial(local io.ReadWriteCloser, p protocol.DialParams) error {
	conn, err := daemonConn()
	if err != nil {
		return err
	}
	params, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req := protocol.Request{JSONRPC: protocol.JSONRPCVersion, ID: json.RawMessage("1"), Method: protocol.StreamDial, Params: params}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		_ = conn.Close()
		return err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	var resp protocol.Response
	if err == nil {
		err = json.Unmarshal(line, &resp)
	}
	if err == nil && resp.Error != nil {
		err = resp.Error
	}
	if err != nil {
		_ = conn.Close()
		return err
	}
	return splice.Splice(local, daemonStream{r, conn})
}

type daemonStream struct {
	io.Reader
	*net.UnixConn
}

func (s daemonStream) Read(p []byte) (int, error) { return s.Reader.Read(p) }
