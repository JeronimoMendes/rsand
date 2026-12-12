// Package transport reaches a Server. Each transport decides how to carry
// control calls and streams (ADR 0002).
package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type Transport interface {
	// Control opens a stream that carries JSON-RPC control calls.
	Control(ctx context.Context) (io.ReadWriteCloser, error)
	// Dial opens a stream of raw bytes to port on the Sandbox's interface.
	// The returned stream supports CloseWrite; Close reports why the Server
	// ended the stream, if it failed.
	Dial(ctx context.Context, sandbox string, port int) (io.ReadWriteCloser, error)
}

// SSH reaches the Server through an ~/.ssh/config alias or hostname.
func SSH(host string) Transport {
	return command{argv: []string{"ssh", "-T", "-e", "none", host, "rsand-server"}}
}

// LocalExec runs the Server's bridge, argv followed by its arguments, as a
// local process, e.g. in tests.
func LocalExec(argv ...string) Transport {
	return command{argv: argv}
}

type command struct{ argv []string }

func (c command) Control(ctx context.Context) (io.ReadWriteCloser, error) {
	return c.start(ctx, os.Stderr, "--stdio")
}

func (c command) Dial(ctx context.Context, sandbox string, port int) (io.ReadWriteCloser, error) {
	var stderr bytes.Buffer
	p, err := c.start(ctx, &stderr, "dial", sandbox, strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	p.stderr = &stderr
	return p, nil
}

func (c command) start(ctx context.Context, stderr io.Writer, args ...string) (*process, error) {
	argv := append(append([]string{}, c.argv...), args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stderr = stderr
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
	stderr *bytes.Buffer
}

func (p *process) CloseWrite() error { return p.WriteCloser.Close() }

func (p *process) Close() error {
	err := p.WriteCloser.Close()
	if werr := p.cmd.Wait(); werr != nil {
		if p.stderr != nil && p.stderr.Len() > 0 {
			werr = fmt.Errorf("%s", strings.TrimSpace(p.stderr.String()))
		}
		err = errors.Join(err, werr)
	}
	return err
}
