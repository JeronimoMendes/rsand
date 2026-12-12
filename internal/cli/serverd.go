package cli

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/backend/docker"
	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

func RsandServerd(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand-serverd", "The rsand Server daemon")
	hostname, _ := os.Hostname()
	socket := root.Flags().String("socket", socketPath(), "Unix socket to listen on")
	name := root.Flags().String("name", hostname, "the Server name reported to clients")
	group := root.Flags().String("group", "rsand", "Unix group whose members are Users")
	dataDir := root.Flags().String("data-dir", "/var/lib/rsand", "where Sandboxes keep their workspace and inner Docker data")
	baseImage := root.Flags().String("base-image", "rsand/base:latest", "the image Sandboxes are created from")
	tmux := root.Flags().String("tmux", "/usr/lib/rsand/tmux", "a static tmux binary, mounted into Sandboxes to run Sessions")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		backend, err := docker.New(docker.Config{DataDir: *dataDir, BaseImage: *baseImage, TmuxBinary: *tmux})
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		_ = os.Remove(*socket)
		ln, err := net.Listen("unix", *socket)
		if err != nil {
			return err
		}
		// Any local account may connect; the daemon admits only members of the group.
		if err := os.Chmod(*socket, 0o666); err != nil {
			return err
		}
		context.AfterFunc(ctx, func() { _ = ln.Close() })

		log := slog.New(slog.NewTextHandler(stderr, nil))
		d := daemon.New(daemon.Config{
			Name:   *name,
			Group:  *group,
			Limits: protocol.Limits{DefaultTTL: "8h", MaxTTL: "72h", CPU: 4, Memory: "8g"},
			Logger: log,
		}, backend)
		log.Info("listening", "socket", *socket, "server", *name)
		err = d.Serve(ctx, ln)
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	return execute(root, args, stdout, stderr)
}
