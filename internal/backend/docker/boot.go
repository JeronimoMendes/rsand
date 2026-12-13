package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

const (
	bootTimeout = 90 * time.Second
	bootHook    = "/workspace/.rsand/boot"
)

// boot runs on every start of a Sandbox: it starts the inner dockerd, then
// the boot hook. A failing hook leaves the Sandbox boot_failed but alive.
func (b *Backend) boot(ctx context.Context, name string, progress daemon.Progress) error {
	b.setPhase(name, protocol.StatusBooting)
	progress(protocol.StatusBooting, "starting Docker")
	id := resourceName(name)
	err := b.startDocker(ctx, id)
	if err == nil {
		err = b.runHook(ctx, id, progress)
	}
	if err != nil {
		b.setPhase(name, protocol.StatusBootFailed)
	} else {
		b.setPhase(name, "")
	}
	return err
}

// runHook runs the boot hook as the Sandbox user, if it is executable, and
// reports each line of its output as progress.
func (b *Backend) runHook(ctx context.Context, id string, progress daemon.Progress) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	go func() {
		code, err := b.run(ctx, id, client.ExecCreateOptions{
			User:       sandboxUser,
			WorkingDir: "/workspace",
			Cmd:        []string{"sh", "-c", "[ -x " + bootHook + " ] || exit 0; exec " + bootHook},
		}, pw)
		if err == nil && code != 0 {
			err = protocol.NewError(protocol.ErrBootFailed, fmt.Sprintf("the boot hook exited %d", code))
		}
		_ = pw.CloseWithError(err)
	}()
	lines := bufio.NewScanner(pr)
	for lines.Scan() {
		progress(protocol.StatusBooting, lines.Text())
	}
	return lines.Err()
}

// startDocker starts the Sandbox's inner dockerd, unless it is already up,
// and waits until the Sandbox user can reach it. A committed image may contain
// stale pid files and containerd task directories.
func (b *Backend) startDocker(ctx context.Context, id string) error {
	code, err := b.run(ctx, id, client.ExecCreateOptions{
		User: sandboxUser,
		Cmd:  []string{"sh", "-c", "command -v dockerd >/dev/null && docker compose version"},
	}, io.Discard)
	if err != nil {
		return err
	}
	if code != 0 {
		return protocol.NewError(protocol.ErrUnsupported, "a Sandbox image must provide dockerd and the Docker Compose plugin")
	}
	if err := b.configureRegistryMirror(ctx, id); err != nil {
		return err
	}
	if _, err := b.exec(ctx, id, sandboxUser, "docker", "info"); err == nil {
		_, err = b.exec(ctx, id, "0", "sh", "-c", "kill -HUP $(cat /var/run/docker.pid)")
		return err
	}
	ex, err := b.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		User: "0",
		Cmd: []string{"sh", "-c", "rm -rf /var/run/docker && rm -f /var/run/docker.pid /var/run/docker.sock && " +
			"exec dockerd >/var/log/dockerd.log 2>&1"},
	})
	if err != nil {
		return err
	}
	if _, err := b.docker.ExecStart(ctx, ex.ID, client.ExecStartOptions{Detach: true}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bootTimeout)
	defer cancel()
	for {
		out, err := b.exec(ctx, id, sandboxUser, "docker", "info")
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			log, _ := b.exec(context.WithoutCancel(ctx), id, "0", "tail", "-n", "20", "/var/log/dockerd.log")
			return fmt.Errorf("inner dockerd did not start: %w\n%s\n%s", err, out, log)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (b *Backend) configureRegistryMirror(ctx context.Context, id string) error {
	raw, err := b.exec(ctx, id, "0", "sh", "-c", "mkdir -p /etc/docker; [ ! -f /etc/docker/daemon.json ] || cat /etc/docker/daemon.json")
	if err != nil {
		return err
	}
	config := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			return fmt.Errorf("inner daemon.json: %w", err)
		}
		if config == nil {
			config = map[string]any{}
		}
	}
	if b.cfg.RegistryMirror == "" {
		delete(config, "registry-mirrors")
	} else {
		config["registry-mirrors"] = []string{b.cfg.RegistryMirror}
	}
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	_, err = b.exec(ctx, id, "0", "sh", "-c", `printf '%s\n' "$1" >/etc/docker/daemon.json`, "sh", string(data))
	return err
}
