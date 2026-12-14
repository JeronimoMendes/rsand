package cli

import (
	"errors"
	"os"
	"os/exec"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/stream"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func execCmd(serverTransport func() (transport.Transport, error)) *cobra.Command {
	return newExecCmd("Run a command in a Sandbox without a terminal", func(cmd *cobra.Command, p protocol.ExecParams) error {
		t, err := serverTransport()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		c, err := client.Connect(ctx, t)
		if err != nil {
			return err
		}
		err = c.Require(protocol.CapExec)
		_ = c.Close()
		if err != nil {
			return err
		}
		remote := t.Exec(ctx, p)
		remote.Stdin, remote.Stdout, remote.Stderr = os.Stdin, cmd.OutOrStdout(), cmd.ErrOrStderr()
		err = remote.Run()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
			return execStatus(exit.ExitCode())
		}
		return err
	})
}

func bridgeExecCmd() *cobra.Command {
	return newExecCmd("Carry a non-TTY command between this SSH session and the daemon", func(cmd *cobra.Command, p protocol.ExecParams) error {
		conn, err := daemonConn()
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		code, err := stream.BridgeExec(conn, p, os.Stdin, cmd.OutOrStdout(), cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		if code != 0 {
			return execStatus(code)
		}
		return nil
	})
}

func newExecCmd(short string, run func(*cobra.Command, protocol.ExecParams) error) *cobra.Command {
	return &cobra.Command{
		Use:   "exec <sandbox> -- <cmd> [args...]",
		Short: short,
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 1 || len(args) < 2 || args[0] == "" || args[1] == "" {
				return errors.New("want <sandbox> -- <cmd> [args...]")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd, protocol.ExecParams{Sandbox: args[0], Command: args[1:]})
		},
	}
}

// A command exit is not a CLI diagnostic; stderr has already been streamed.
type execStatus int

func (s execStatus) Error() string { return "exit status " + strconv.Itoa(int(s)) }
