package cli

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/backend/docker"
	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/internal/install"
	"github.com/JeronimoMendes/rsand/internal/serverconfig"
	"github.com/JeronimoMendes/rsand/protocol"
)

func RsandServerd(args []string, stdout, stderr io.Writer) int {
	root := newRoot("rsand-serverd", "The rsand Server daemon")
	hostname, _ := os.Hostname()
	socket := root.Flags().String("socket", socketPath(), "Unix socket to listen on")
	name := root.Flags().String("name", hostname, "the Server name reported to clients")
	group := root.Flags().String("group", install.Group, "Unix group whose members are Users")
	dataDir := root.Flags().String("data-dir", install.DataDir, "where the Server keeps Profiles, workspaces and inner Docker data")
	baseImage := root.Flags().String("base-image", install.BaseImage, "the image Sandboxes are created from")
	tmux := root.Flags().String("tmux", install.TmuxBinary, "a static tmux binary, mounted into Sandboxes to run Sessions")
	configPath := root.Flags().String("config", serverconfig.DefaultPath, "the Server config file")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		cfg, err := serverconfig.Load(*configPath)
		if err != nil {
			return err
		}
		backend, err := docker.New(docker.Config{DataDir: *dataDir, BaseImage: *baseImage, RegistryCredentials: cfg.RegistryCredentials, RegistryMirror: cfg.RegistryMirror, TmuxBinary: *tmux})
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		log := slog.New(slog.NewTextHandler(stderr, nil))
		if err := backend.Restart(ctx, log); err != nil {
			return err
		}
		d := daemon.New(daemon.Config{
			Name:                *name,
			Group:               *group,
			Capabilities:        []protocol.Capability{protocol.CapServices, protocol.CapFork},
			Limits:              cfg.Limits,
			AllowedRegistries:   cfg.AllowedRegistries,
			ExpiryNoticeOffsets: cfg.ExpiryNoticeOffsets,
			Logger:              log,
		}, backend)
		if err := d.Restore(ctx); err != nil {
			return err
		}
		ln, err := listenForGroup(*socket, *group)
		if err != nil {
			return err
		}
		defer func() { _ = ln.Close() }()
		context.AfterFunc(ctx, func() { _ = ln.Close() })
		log.Info("listening", "socket", *socket, "server", *name)
		err = d.Serve(ctx, ln)
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	return execute(root, args, stdout, stderr)
}

func listenForGroup(socket, group string) (net.Listener, error) {
	g, err := user.LookupGroup(group)
	if err != nil {
		return nil, err
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(socket, -1, gid); err != nil {
		_ = ln.Close()
		return nil, err
	}
	if err := os.Chmod(socket, 0o660); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
