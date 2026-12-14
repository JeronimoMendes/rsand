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

	"github.com/JeronimoMendes/rsand/protocol"
)

type Transport interface {
	// Control opens a stream that carries JSON-RPC control calls.
	Control(ctx context.Context) (io.ReadWriteCloser, error)
	// Dial opens a stream of raw bytes to a port on the Sandbox's interface.
	// The returned stream supports CloseWrite; Close reports why the Server
	// ended the stream, if it failed.
	Dial(ctx context.Context, target protocol.DialParams) (io.ReadWriteCloser, error)
	// ProfilePush sends a tar archive and waits for the Server's result.
	ProfilePush(ctx context.Context, archive io.Reader) error
	// Attach returns the command that carries an attach stream with args.
	// With tty, the stream is a terminal and the command expects one.
	Attach(ctx context.Context, tty bool, args ...string) *exec.Cmd
	// Exec carries a command's stdio and exit status, without a terminal.
	Exec(ctx context.Context, target protocol.ExecParams) *exec.Cmd
}

// SSH reaches the Server through an ~/.ssh/config alias or hostname.
func SSH(host string) Transport {
	return sshTransport{command{argv: []string{"ssh", "-T", "-e", "none", "--", host, "rsand-server"}, remoteShell: true}, host}
}

type sshTransport struct {
	command
	host string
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
	return exec.CommandContext(ctx, "ssh", mode, "-e", "none", "-q", "--", s.host, strings.Join(remote, " "))
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// LocalExec runs the Server's bridge, argv followed by its arguments, as a
// local process, e.g. in tests.
func LocalExec(argv ...string) Transport { return command{argv: argv} }

type command struct {
	argv        []string
	remoteShell bool
}

func (c command) Control(ctx context.Context) (io.ReadWriteCloser, error) {
	return c.start(ctx, os.Stderr, "--stdio")
}

func (c command) Attach(ctx context.Context, _ bool, args ...string) *exec.Cmd {
	return c.cmd(ctx, append([]string{"attach"}, args...)...)
}

func (c command) Exec(ctx context.Context, target protocol.ExecParams) *exec.Cmd {
	return c.cmd(ctx, append([]string{"exec", target.Sandbox, "--"}, target.Command...)...)
}

func (c command) cmd(ctx context.Context, args ...string) *exec.Cmd {
	argv := append([]string{}, c.argv...)
	for _, arg := range args {
		if c.remoteShell {
			arg = quote(arg)
		}
		argv = append(argv, arg)
	}
	return exec.CommandContext(ctx, argv[0], argv[1:]...)
}

func (c command) Dial(ctx context.Context, target protocol.DialParams) (io.ReadWriteCloser, error) {
	args := []string{"dial"}
	if target.Service != "" {
		args = append(args, "--service="+target.Service)
	}
	if strings.HasPrefix(target.Sandbox, "-") {
		args = append(args, "--")
	}
	args = append(args, target.Sandbox)
	if target.Service == "" || target.Port != 0 {
		args = append(args, strconv.Itoa(target.Port))
	}
	var stderr bytes.Buffer
	p, err := c.start(ctx, &stderr, args...)
	if err != nil {
		return nil, err
	}
	p.stderr = &stderr
	return p, nil
}

func (c command) ProfilePush(ctx context.Context, archive io.Reader) error {
	cmd := c.cmd(ctx, "profile-push")
	cmd.Stdin = archive
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) > 0 {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return err
}

func (c command) start(ctx context.Context, stderr io.Writer, args ...string) (*process, error) {
	cmd := c.cmd(ctx, args...)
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
