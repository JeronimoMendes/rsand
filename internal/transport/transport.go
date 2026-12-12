// Package transport reaches a Server. Each transport decides how to carry
// control calls and streams (ADR 0002).
package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
)

type Transport interface {
	// Control opens a stream that carries JSON-RPC control calls.
	Control(ctx context.Context) (io.ReadWriteCloser, error)
}

// SSH reaches the Server through an ~/.ssh/config alias or hostname.
func SSH(host string) Transport {
	return command{argv: []string{"ssh", "-T", "-e", "none", host, "rsand-server", "--stdio"}}
}

// LocalExec runs the Server's bridge as a local process, e.g. in tests.
func LocalExec(path string, args ...string) Transport {
	return command{argv: append([]string{path}, args...)}
}

type command struct{ argv []string }

func (c command) Control(ctx context.Context) (io.ReadWriteCloser, error) {
	cmd := exec.CommandContext(ctx, c.argv[0], c.argv[1:]...)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &process{cmd: cmd, WriteCloser: stdin, Reader: stdout}, nil
}

type process struct {
	cmd *exec.Cmd
	io.WriteCloser
	io.Reader
}

func (p *process) Close() error {
	err := p.WriteCloser.Close()
	return errors.Join(err, p.cmd.Wait())
}
