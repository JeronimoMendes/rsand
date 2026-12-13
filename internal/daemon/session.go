package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"

	attachstream "github.com/JeronimoMendes/rsand/internal/stream"
	"github.com/JeronimoMendes/rsand/protocol"
)

func (d *Daemon) attach(ctx context.Context, user string, log *slog.Logger, conn net.Conn, in io.Reader, req protocol.Request) {
	var p attachstream.AttachParams
	s, err := protocol.Session{}, decode(req.Params, &p)
	if err == nil {
		s, err = d.openSession(ctx, user, p)
	}
	if err != nil {
		if _, ok := errors.AsType[*protocol.Error](err); !ok {
			log.Error("attach failed", "sandbox", p.Sandbox, "err", err)
		}
		_ = attachstream.Reply(conn, req.ID, s, err)
		return
	}
	if err := attachstream.Reply(conn, req.ID, s, nil); err != nil {
		return
	}
	if p.History {
		if err := d.backend.SessionHistory(ctx, user, p.Sandbox, s.Name, conn); err != nil {
			log.Error("history", "sandbox", p.Sandbox, "session", s.Name, "err", err)
		}
		return
	}

	log.Info("attach", "sandbox", p.Sandbox, "session", s.Name)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resize := make(chan attachstream.Size, 1)
	input, inputW := io.Pipe()
	defer func() { _ = input.Close() }()
	go func() {
		err := attachstream.ReadInput(in, inputW, func(size attachstream.Size) {
			select {
			case resize <- size:
			case <-ctx.Done():
			}
		})
		_ = inputW.CloseWithError(err)
	}()
	tty := TTY{In: input, Out: conn, Term: p.Term, Size: p.Size, Resize: resize}
	if err := d.backend.AttachSession(ctx, user, p.Sandbox, s.Name, tty); err != nil {
		log.Error("attach", "sandbox", p.Sandbox, "session", s.Name, "err", err)
	}
	log.Info("detach", "sandbox", p.Sandbox, "session", s.Name)
}

// openSession finds the Session p joins, starting it first if p names none.
func (d *Daemon) openSession(ctx context.Context, user string, p attachstream.AttachParams) (protocol.Session, error) {
	if p.History && p.Session == "" {
		return protocol.Session{}, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "history needs a Session"}
	}
	sessions, err := d.backend.ListSessions(ctx, user, p.Sandbox)
	if err != nil {
		return protocol.Session{}, err
	}
	if p.Session != "" {
		if i := slices.IndexFunc(sessions, func(s protocol.Session) bool { return s.Name == p.Session }); i >= 0 {
			return sessions[i], nil
		}
		return protocol.Session{}, protocol.NewError(protocol.ErrNotFound, "no Session named "+p.Session+" in "+p.Sandbox)
	}
	taken := make([]string, len(sessions))
	for i, s := range sessions {
		taken[i] = s.Name
	}
	for {
		name := sessionName(p.Command, taken)
		s, err := d.backend.StartSession(ctx, user, p.Sandbox, SessionSpec{Name: name, Command: p.Command, Size: p.Size})
		if protocol.CodeOf(err) != protocol.ErrNameTaken {
			return s, err
		}
		taken = append(taken, name)
	}
}

var unsafeSessionChars = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// sessionName names a Session after its command: claude, then claude-2.
func sessionName(command []string, taken []string) string {
	base := "shell"
	if len(command) > 0 {
		if b := unsafeSessionChars.ReplaceAllString(path.Base(command[0]), "-"); b != "" && b != "-" {
			base = b
		}
	}
	name := base
	for n := 2; slices.Contains(taken, name); n++ {
		name = base + "-" + strconv.Itoa(n)
	}
	return name
}
