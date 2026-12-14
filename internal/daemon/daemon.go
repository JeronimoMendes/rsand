// Package daemon is rsand-serverd: it serves the protocol on a Unix socket to
// Users identified by the socket's peer credentials, and drives a Backend.
package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/internal/peercred"
	attachstream "github.com/JeronimoMendes/rsand/internal/stream"
	"github.com/JeronimoMendes/rsand/protocol"
)

// Backend runs Sandboxes. Nothing it returns may reach a client except
// through protocol records. Sandbox names are unique per Server: a Backend
// returns name_taken for a name in use, not_found for a name not in use and
// forbidden for another User's Sandbox.
type Backend interface {
	// CreateSandbox returns once the Sandbox is running. Once the name is
	// known to be free it reports creating, then booting, and any other
	// progress in between, through progress. If the boot hook fails it
	// returns boot_failed and leaves the Sandbox alive.
	CreateSandbox(ctx context.Context, spec SandboxSpec, progress Progress) (protocol.Sandbox, error)
	ListSandboxes(ctx context.Context, owner string) ([]protocol.Sandbox, error)
	GetSandbox(ctx context.Context, owner, name string) (protocol.Sandbox, error)
	// KillSandbox destroys the Sandbox along with its workspace and inner
	// Docker data.
	KillSandbox(ctx context.Context, owner, name string) error
	ExtendSandbox(ctx context.Context, owner, name string, expiresAt time.Time) (protocol.Sandbox, error)
	// AllSandboxes lists every User's Sandboxes, for rebuilding state on start.
	AllSandboxes(ctx context.Context) ([]protocol.Sandbox, error)
	// DialSandbox connects to port on the Sandbox's interface, resolving
	// its address now. Failures a User can act on are *protocol.Error.
	DialSandbox(ctx context.Context, owner, name string, port int) (net.Conn, error)
	// ListServices returns the Sandbox's services with published TCP ports,
	// each port once per service and in ascending order.
	ListServices(ctx context.Context, owner, name string) ([]protocol.Service, error)

	// ListSessions lists a running Sandbox's Sessions.
	ListSessions(ctx context.Context, owner, sandbox string) ([]protocol.Session, error)
	// StartSession starts a detached Session, returning name_taken if one
	// named spec.Name exists.
	StartSession(ctx context.Context, owner, sandbox string, spec SessionSpec) (protocol.Session, error)
	// AttachSession connects tty to a Session until the Session ends or
	// tty.In does. Other clients and the Session keep running.
	AttachSession(ctx context.Context, owner, sandbox, session string, tty TTY) error
	// SessionHistory writes a Session's scrollback to w.
	SessionHistory(ctx context.Context, owner, sandbox, session string, w io.Writer) error
	// NotifySessions displays a notice to attached clients if the Sandbox and its Expiry still match.
	NotifySessions(ctx context.Context, sandbox protocol.Sandbox, message string) error
}

type SessionSpec struct {
	Name string
	// Command runs in the Session; empty means the Sandbox user's shell.
	Command []string
	Size    attachstream.Size
}

// TTY is one client's terminal.
type TTY struct {
	In     io.Reader
	Out    io.Writer
	Term   string
	Size   attachstream.Size
	Resize <-chan attachstream.Size
}

// SandboxSpec is everything the Server decided about a new Sandbox.
type SandboxSpec struct {
	Owner string
	Name  string
	// An empty Source requests the Base Image.
	Source    protocol.Source
	ExpiresAt time.Time
	Resources protocol.Resources
}

type Progress func(status protocol.SandboxStatus, message string)

type Config struct {
	Name         string
	Group        string
	Capabilities []protocol.Capability
	Limits       protocol.Limits
	// AllowedRegistries are the registries outer images may come from; nil
	// allows any.
	AllowedRegistries []string
	// ExpiryNoticeOffsets defaults to 30 and 5 minutes when unset.
	ExpiryNoticeOffsets [2]time.Duration
	Logger              *slog.Logger
}

type Daemon struct {
	cfg     Config
	backend Backend
	log     *slog.Logger
	timers  timers

	mu       sync.Mutex
	creating map[string]int // per owner, Sandboxes being created
}

func New(cfg Config, backend Backend) *Daemon {
	if cfg.Capabilities == nil {
		cfg.Capabilities = []protocol.Capability{}
	}
	if _, ok := backend.(TemplateBackend); ok && !slices.Contains(cfg.Capabilities, protocol.CapTemplates) {
		cfg.Capabilities = append(slices.Clone(cfg.Capabilities), protocol.CapTemplates)
	}
	if _, ok := backend.(ProfileBackend); ok && !slices.Contains(cfg.Capabilities, protocol.CapProfilePush) {
		cfg.Capabilities = append(slices.Clone(cfg.Capabilities), protocol.CapProfilePush)
	}
	if _, ok := backend.(ExecBackend); ok && !slices.Contains(cfg.Capabilities, protocol.CapExec) {
		cfg.Capabilities = append(slices.Clone(cfg.Capabilities), protocol.CapExec)
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	offsets := cfg.ExpiryNoticeOffsets
	if offsets == [2]time.Duration{} {
		offsets = [2]time.Duration{30 * time.Minute, 5 * time.Minute}
	}
	d := &Daemon{cfg: cfg, backend: backend, log: log, creating: map[string]int{}}
	d.timers.offsets, d.timers.notice = offsets, d.notice
	return d
}

// Serve accepts connections on ln until it is closed.
func (d *Daemon) Serve(ctx context.Context, ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go d.serveConn(ctx, conn.(*net.UnixConn))
	}
}

func (d *Daemon) serveConn(ctx context.Context, conn *net.UnixConn) {
	defer func() { _ = conn.Close() }()
	u, err := peercred.User(conn)
	if err != nil {
		d.log.Error("identify peer", "err", err)
		return
	}
	log := d.log.With("user", u.Username)
	member, err := peercred.InGroup(u, d.cfg.Group)
	if err != nil {
		log.Error("check group", "group", d.cfg.Group, "err", err)
		return
	}
	if !member {
		log.Warn("rejected: not in group", "group", d.cfg.Group)
		reject := protocol.NewError(protocol.ErrForbidden, fmt.Sprintf("user %s is not in the %s group on this Server", u.Username, d.cfg.Group))
		_ = jsonrpc.Serve(ctx, conn, func(context.Context, string, json.RawMessage) (any, error) { return nil, reject })
		return
	}
	r := bufio.NewReader(conn)
	first, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req protocol.Request
	if json.Unmarshal(first, &req) == nil {
		bridge := stream{r, conn}
		switch req.Method {
		case protocol.StreamDial:
			d.dial(ctx, u.Username, log, bridge, req)
			return
		case protocol.StreamProfilePush:
			d.profilePush(ctx, u.Username, log, bridge, req)
			return
		case attachstream.MethodAttach:
			d.attach(ctx, u.Username, log, bridge, req)
			return
		case protocol.StreamExec:
			d.exec(ctx, u.Username, log, bridge, req)
			return
		}
	}
	log.Info("connected")
	if err := jsonrpc.Serve(ctx, stream{io.MultiReader(bytes.NewReader(first), r), conn}, d.handler(u.Username, log)); err != nil {
		log.Error("connection", "err", err)
	}
}

func (d *Daemon) handler(user string, log *slog.Logger) jsonrpc.Handler {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		log.Info("call", "method", method)
		result, err := d.call(ctx, user, method, params)
		if err != nil {
			pe, ok := errors.AsType[*protocol.Error](err)
			if !ok {
				log.Error("call failed", "method", method, "err", err)
				return nil, &protocol.Error{Code: protocol.CodeInternalError, Message: "internal Server error"}
			}
			if error(pe) != err {
				log.Warn("call failed", "method", method, "err", err)
			}
			return nil, pe
		}
		return result, nil
	}
}

func handle[P, R any](params json.RawMessage, fn func(P) (R, error)) (R, error) {
	var p P
	if err := decode(params, &p); err != nil {
		var zero R
		return zero, err
	}
	return fn(p)
}

func (d *Daemon) call(ctx context.Context, user, method string, params json.RawMessage) (any, error) {
	switch method {
	case protocol.MethodHello:
		return protocol.Hello{
			Protocol:     protocol.Version,
			Server:       d.cfg.Name,
			Capabilities: d.cfg.Capabilities,
			Limits:       d.cfg.Limits,
		}, nil
	case protocol.MethodSandboxList:
		sandboxes, err := d.backend.ListSandboxes(ctx, user)
		if err != nil {
			return nil, err
		}
		if sandboxes == nil {
			sandboxes = []protocol.Sandbox{}
		}
		return protocol.SandboxListResult{Sandboxes: sandboxes}, nil
	case protocol.MethodSandboxCreate:
		return handle(params, func(p protocol.SandboxCreateParams) (protocol.Sandbox, error) {
			return d.create(ctx, user, p)
		})
	case protocol.MethodSandboxGet:
		return handle(params, func(p protocol.SandboxRef) (protocol.Sandbox, error) {
			return d.backend.GetSandbox(ctx, user, p.Name)
		})
	case protocol.MethodSandboxKill:
		return handle(params, func(p protocol.SandboxRef) (struct{}, error) {
			if err := d.backend.KillSandbox(ctx, user, p.Name); err != nil {
				return struct{}{}, err
			}
			d.timers.cancel(user, p.Name)
			return struct{}{}, nil
		})
	case protocol.MethodSandboxExtend:
		return handle(params, func(p protocol.SandboxExtendParams) (protocol.Sandbox, error) {
			return d.extend(ctx, user, p)
		})
	case protocol.MethodSandboxSave, protocol.MethodTemplateList, protocol.MethodTemplateDelete:
		return d.templateCall(ctx, user, method, params)
	case protocol.MethodSessionList:
		return handle(params, func(p protocol.SandboxRef) (protocol.SessionListResult, error) {
			sessions, err := d.backend.ListSessions(ctx, user, p.Name)
			if sessions == nil {
				sessions = []protocol.Session{}
			}
			return protocol.SessionListResult{Sessions: sessions}, err
		})
	case protocol.MethodServiceList:
		return handle(params, func(p protocol.SandboxRef) (protocol.ServiceListResult, error) {
			services, err := d.listServices(ctx, user, p.Name)
			if services == nil {
				services = []protocol.Service{}
			}
			return protocol.ServiceListResult{Services: services}, err
		})
	}
	return nil, &protocol.Error{Code: protocol.CodeMethodNotFound, Message: "unknown method " + method}
}

func (d *Daemon) listServices(ctx context.Context, user, sandbox string) ([]protocol.Service, error) {
	if !slices.Contains(d.cfg.Capabilities, protocol.CapServices) {
		return nil, protocol.NewError(protocol.ErrUnsupported, "this Server doesn't support services")
	}
	return d.backend.ListServices(ctx, user, sandbox)
}
