package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/daemon"
)

// exec runs cmd in container id as user and returns its combined output,
// failing if it exits non-zero.
func (b *Backend) exec(ctx context.Context, id, user string, cmd ...string) (string, error) {
	return b.output(ctx, id, client.ExecCreateOptions{User: user, Cmd: cmd})
}

func (b *Backend) output(ctx context.Context, id string, opts client.ExecCreateOptions) (string, error) {
	var out bytes.Buffer
	code, err := b.run(ctx, id, opts, &out)
	if err == nil && code != 0 {
		err = fmt.Errorf("%s exited %d", strings.Join(opts.Cmd, " "), code)
	}
	return out.String(), err
}

func (b *Backend) ExecSandbox(ctx context.Context, owner, sandbox string, command []string, stdio daemon.ExecIO) (int, error) {
	id, err := b.runningSandbox(ctx, owner, sandbox)
	if err != nil {
		return 0, err
	}
	return b.runExec(ctx, id, client.ExecCreateOptions{User: sandboxUser, WorkingDir: "/workspace", Cmd: command}, stdio)
}

func (b *Backend) run(ctx context.Context, id string, opts client.ExecCreateOptions, out io.Writer) (int, error) {
	return b.runExec(ctx, id, opts, daemon.ExecIO{Stdout: out, Stderr: out})
}

func (b *Backend) runExec(ctx context.Context, id string, opts client.ExecCreateOptions, stdio daemon.ExecIO) (int, error) {
	opts.AttachStdin = stdio.Stdin != nil
	opts.AttachStdout, opts.AttachStderr = true, true
	ex, err := b.docker.ExecCreate(ctx, id, opts)
	if err != nil {
		return 0, err
	}
	att, err := b.docker.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, err
	}
	defer att.Close()
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()
	if stdio.Stdin != nil {
		go func() {
			// The command can exit before it reads all input. Keep draining
			// output and inspect its status even if writing stdin fails.
			_, _ = io.Copy(att.Conn, stdio.Stdin)
			_ = att.CloseWrite()
		}()
	}
	if _, err := stdcopy.StdCopy(stdio.Stdout, stdio.Stderr, att.Reader); err != nil {
		return 0, err
	}
	// Docker can close the output stream before publishing the exit code.
	for {
		ins, err := b.docker.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
		if err != nil || !ins.Running {
			return ins.ExitCode, err
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}
