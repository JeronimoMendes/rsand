package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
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

func (b *Backend) run(ctx context.Context, id string, opts client.ExecCreateOptions, out io.Writer) (int, error) {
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
	if _, err := stdcopy.StdCopy(out, out, att.Reader); err != nil {
		return 0, err
	}
	ins, err := b.docker.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
	return ins.ExitCode, err
}
