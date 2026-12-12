// Package transport reaches a Server. Each transport decides how to carry
// control calls and streams (ADR 0002).
package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
)

type Transport interface {
	// Control opens a stream that carries JSON-RPC control calls.
	Control(ctx context.Context) (io.ReadWriteCloser, error)
	// Attach returns the command that carries an attach stream with args.
	// With tty, the stream is a terminal and the command expects one.
	Attach(ctx context.Context, tty bool, args ...string) *exec.Cmd
}

// SSH reaches the Server through an ~/.ssh/config alias or hostname.
func SSH(host string) Transport { return sshTransport{host: host} }

type sshTransport struct{ host string }

func (s sshTransport) Control(ctx context.Context) (io.ReadWriteCloser, error) {
	return start(exec.CommandContext(ctx, "ssh", "-T", "-e", "none", s.host, "rsand-server", "--stdio"))
}

func (s sshTransport) Attach(ctx context.Context, tty bool, args ...string) *exec.Cmd {
	mode := "-T"
	if tty {
		mode = "-tt"
	}
	remote := []string{"rsand-server", "attach"}
	for _, a := range args {
		remote = append(remote, quote(a))
	}
	return exec.CommandContext(ctx, "ssh", mode, "-e", "none", "-q", s.host, strings.Join(remote, " "))
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// LocalExec runs the Server's bridge as a local process, e.g. in tests:
// argv followed by --stdio or attach.
func LocalExec(argv ...string) Transport { return command{argv: argv} }

type command struct{ argv []string }

func (c command) Control(ctx context.Context) (io.ReadWriteCloser, error) {
	return start(c.cmd(ctx, "--stdio"))
}

func (c command) Attach(ctx context.Context, _ bool, args ...string) *exec.Cmd {
	return c.cmd(ctx, append([]string{"attach"}, args...)...)
}

func (c command) cmd(ctx context.Context, args ...string) *exec.Cmd {
	argv := append(append([]string{}, c.argv...), args...)
	return exec.CommandContext(ctx, argv[0], argv[1:]...)
}

func start(cmd *exec.Cmd) (io.ReadWriteCloser, error) {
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
