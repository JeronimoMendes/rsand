package docker

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

//go:embed tmux.conf
var tmuxConf []byte

const (
	tmuxBinPath  = "/opt/rsand/bin/tmux"
	tmuxConfPath = "/opt/rsand/tmux.conf"
)

var sessionEnv = []string{"LANG=C.UTF-8", "TERMINFO_DIRS=/usr/share/terminfo:/lib/terminfo:/etc/terminfo"}

func tmuxCmd(args ...string) []string {
	return append([]string{tmuxBinPath, "-L", "rsand", "-f", tmuxConfPath, "-u"}, args...)
}

// tmux runs a tmux command in a Sandbox as the Sandbox user.
func (b *Backend) tmux(ctx context.Context, id string, args ...string) (string, error) {
	return b.output(ctx, id, client.ExecCreateOptions{User: sandboxUser, Env: sessionEnv, Cmd: tmuxCmd(args...)})
}

func (b *Backend) runningSandbox(ctx context.Context, owner, name string) (string, error) {
	c, err := b.inspect(ctx, owner, name)
	if err != nil {
		return "", err
	}
	if b.status(name, c.State) != protocol.StatusRunning {
		return "", protocol.NewError(protocol.ErrBusy, name+" is not running")
	}
	return c.ID, nil
}

func (b *Backend) ListSessions(ctx context.Context, owner, sandbox string) ([]protocol.Session, error) {
	id, err := b.runningSandbox(ctx, owner, sandbox)
	if err != nil {
		return nil, err
	}
	return b.sessions(ctx, id)
}

func (b *Backend) sessions(ctx context.Context, id string) ([]protocol.Session, error) {
	out, err := b.tmux(ctx, id, "list-sessions", "-F", "#{session_name}|#{session_created}|#{session_attached}|#{@rsand-command}")
	if err != nil {
		if strings.Contains(out, "no server running") || strings.Contains(out, "error connecting") {
			return []protocol.Session{}, nil
		}
		return nil, errors.Join(err, errors.New(out))
	}
	sessions := []protocol.Session{}
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "|", 4)
		if len(f) != 4 {
			continue
		}
		created, _ := strconv.ParseInt(f[1], 10, 64)
		attached, _ := strconv.Atoi(f[2])
		sessions = append(sessions, protocol.Session{Name: f[0], Command: f[3], CreatedAt: time.Unix(created, 0).UTC(), Attached: attached})
	}
	return sessions, nil
}

func (b *Backend) StartSession(ctx context.Context, owner, sandbox string, spec daemon.SessionSpec) (protocol.Session, error) {
	id, err := b.runningSandbox(ctx, owner, sandbox)
	if err != nil {
		return protocol.Session{}, err
	}
	command := strings.Join(spec.Command, " ")
	args := []string{"new-session", "-d", "-s", spec.Name, "-c", "/workspace"}
	if spec.Size.Rows > 0 && spec.Size.Cols > 0 {
		args = append(args, "-x", strconv.Itoa(int(spec.Size.Cols)), "-y", strconv.Itoa(int(spec.Size.Rows)))
	}
	if len(spec.Command) > 0 {
		args = append(args, "--")
		for _, arg := range spec.Command {
			args = append(args, escapeTmuxArg(arg))
		}
	}
	if out, err := b.tmux(ctx, id, append(args, ";", "set-option", "@rsand-command", escapeTmuxArg(command))...); err != nil {
		if strings.Contains(out, "duplicate session") {
			return protocol.Session{}, protocol.NewError(protocol.ErrNameTaken, "a Session named "+spec.Name+" already exists")
		}
		return protocol.Session{}, errors.Join(err, errors.New(out))
	}
	return protocol.Session{Name: spec.Name, Command: command, CreatedAt: time.Now().UTC().Truncate(time.Second)}, nil
}

func escapeTmuxArg(arg string) string {
	if prefix, ok := strings.CutSuffix(arg, ";"); ok {
		return prefix + `\;`
	}
	return arg
}

func (b *Backend) AttachSession(ctx context.Context, owner, sandbox, session string, tty daemon.TTY) error {
	id, err := b.runningSandbox(ctx, owner, sandbox)
	if err != nil {
		return err
	}
	size := client.ConsoleSize{Height: uint(tty.Size.Rows), Width: uint(tty.Size.Cols)}
	// Docker leaves the exec's PTY open when its stream closes. Wait in the
	// background so tmux can still process the client's keystrokes.
	channel := "rsand-detach-" + rand.Text()
	wait := "exec " + strings.Join(tmuxCmd("wait-for", channel), " ")
	args := tmuxCmd("attach-session", "-t", "="+session, ";", "if-shell", "-b", wait, "detach-client")
	cmd := append([]string{"sh", "-c", `
if [ -z "$TERM" ] || ! infocmp -- "$TERM" >/dev/null 2>&1; then
	export TERM=xterm-256color
fi
exec "$@"
`, "sh"}, args...)
	ex, err := b.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		User:         sandboxUser,
		TTY:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		ConsoleSize:  size,
		Env:          append([]string{"TERM=" + tty.Term}, sessionEnv...),
		Cmd:          cmd,
	})
	if err != nil {
		return err
	}
	att, err := b.docker.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: size})
	if err != nil {
		return err
	}
	defer att.Close()

	go func() {
		for {
			select {
			case s := <-tty.Resize:
				_, _ = b.docker.ExecResize(ctx, ex.ID, client.ExecResizeOptions{Height: uint(s.Rows), Width: uint(s.Cols)})
			case <-ctx.Done():
				return
			}
		}
	}()
	input, output := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := io.Copy(att.Conn, tty.In)
		input <- err
	}()
	go func() {
		_, err := io.Copy(tty.Out, att.Reader)
		output <- err
	}()
	ended := false
	select {
	case err = <-output:
		ended = err == nil
	case err = <-input:
	case <-ctx.Done():
		err = ctx.Err()
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, detachErr := b.tmux(cleanup, id, "wait-for", "-S", channel)
	if ended {
		return nil
	}
	return errors.Join(err, detachErr)
}

func (b *Backend) NotifySessions(ctx context.Context, expected protocol.Sandbox, message string) error {
	c, err := b.inspect(ctx, expected.Owner, expected.Name)
	if err != nil {
		return err
	}
	s := b.sandbox(c)
	if s.ID != expected.ID || !s.ExpiresAt.Equal(expected.ExpiresAt) || s.Status != protocol.StatusRunning {
		return nil
	}
	sessions, err := b.sessions(ctx, c.ID)
	if err != nil {
		return err
	}
	var failures error
	for _, session := range sessions {
		if session.Attached == 0 {
			continue
		}
		out, err := b.tmux(ctx, c.ID, "list-clients", "-t", "="+session.Name, "-F", "#{client_name}")
		if err != nil {
			failures = errors.Join(failures, err, errors.New(out))
			continue
		}
		for line := range strings.Lines(out) {
			if name := strings.TrimSpace(line); name != "" {
				if out, err := b.tmux(ctx, c.ID, "display-message", "-c", name, "-d", "15000", "-N", message); err != nil {
					failures = errors.Join(failures, err, errors.New(out))
				}
			}
		}
	}
	return failures
}

func (b *Backend) SessionHistory(ctx context.Context, owner, sandbox, session string, w io.Writer) error {
	id, err := b.runningSandbox(ctx, owner, sandbox)
	if err != nil {
		return err
	}
	out, err := b.tmux(ctx, id, "capture-pane", "-p", "-J", "-S", "-", "-E", "-", "-t", "="+session+":")
	if err != nil {
		return errors.Join(err, errors.New(out))
	}
	_, err = io.WriteString(w, out)
	return err
}
