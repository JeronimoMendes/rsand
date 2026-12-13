package docker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/protocol"
)

const labelForkImage = "rsand.fork-image"

func forkImage(name string) string { return "rsand-fork/snapshot:" + name }

func (b *Backend) discardForkImage(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := b.docker.ImageRemove(ctx, forkImage(name), client.ImageRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
		slog.Error("remove Fork snapshot", "sandbox", name, "err", err)
	}
}

func sandboxBusy(name string) error {
	return protocol.NewError(protocol.ErrBusy, "Sandbox "+name+" is busy")
}

func (b *Backend) beginSandboxOperation(ctx context.Context, owner, name string) (container.InspectResponse, func(), error) {
	b.mu.Lock()
	busy := b.operations[name]
	if !busy {
		b.operations[name] = true
	}
	b.mu.Unlock()
	unlock := func() {
		b.mu.Lock()
		delete(b.operations, name)
		b.mu.Unlock()
	}
	c, err := b.inspect(ctx, owner, name)
	if busy {
		if err == nil {
			err = sandboxBusy(name)
		}
		return c, nil, err
	}
	if err != nil {
		unlock()
		return c, nil, err
	}
	return c, unlock, nil
}

// snapshot captures a Sandbox into a caller-owned image reference and directory.
// The caller publishes or cleans up those artifacts after this step returns.
func (b *Backend) snapshot(ctx context.Context, owner, name, dest string, commit client.ContainerCommitOptions) (source protocol.Source, err error) {
	c, unlock, err := b.beginSandboxOperation(ctx, owner, name)
	if err != nil {
		return source, err
	}
	defer unlock()
	s := b.sandbox(c)
	if s.Status != protocol.StatusRunning && s.Status != protocol.StatusBootFailed {
		return source, sandboxBusy(name)
	}
	if !slices.ContainsFunc(c.Mounts, func(m container.MountPoint) bool { return m.Destination == sandboxHome }) {
		return source, protocol.NewError(protocol.ErrUnsupported, "recreate Sandbox "+name+" before saving it: its home is not mounted")
	}
	b.setPhase(name, protocol.StatusPaused)
	previous := protocol.SandboxStatus("")
	if s.Status == protocol.StatusBootFailed {
		previous = s.Status
	}
	defer b.setPhase(name, previous)
	if _, err := b.docker.ContainerPause(ctx, c.ID, client.ContainerPauseOptions{}); err != nil {
		return source, err
	}
	defer func() {
		resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if _, resumeErr := b.docker.ContainerUnpause(resumeCtx, c.ID, client.ContainerUnpauseOptions{}); resumeErr != nil {
			err = errors.Join(err, fmt.Errorf("resume Sandbox %s: %w", name, resumeErr))
		}
	}()

	if _, err := b.docker.ContainerCommit(ctx, c.ID, commit); err != nil {
		return source, err
	}
	// Docker commit excludes bind mounts. Only these two mounts are copied, not the Profile.
	return s.Source, copySnapshotData(ctx, b.sandboxDir(name), dest)
}

func copySnapshotData(ctx context.Context, source, dest string) error {
	out, err := exec.CommandContext(ctx, "cp", "-a", "--reflink=auto", "--",
		filepath.Join(source, "workspace"), filepath.Join(source, "docker"), dest).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy Sandbox data: %w: %s", err, out)
	}
	return nil
}
