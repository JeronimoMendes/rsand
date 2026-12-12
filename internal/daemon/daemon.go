// Package daemon is rsand-serverd: it serves the protocol on a Unix socket to
// Users identified by the socket's peer credentials, and drives a Backend.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"

	"github.com/JeronimoMendes/rsand/internal/jsonrpc"
	"github.com/JeronimoMendes/rsand/internal/peercred"
	"github.com/JeronimoMendes/rsand/protocol"
)

// Backend runs Sandboxes. Nothing it returns may reach a client except
// through protocol records.
type Backend interface {
	ListSandboxes(ctx context.Context, owner string) ([]protocol.Sandbox, error)
}

type Config struct {
	Name         string
	Group        string
	Capabilities []protocol.Capability
	Limits       protocol.Limits
	Logger       *slog.Logger
}

type Daemon struct {
	cfg     Config
	backend Backend
	log     *slog.Logger
}

func New(cfg Config, backend Backend) *Daemon {
	if cfg.Capabilities == nil {
		cfg.Capabilities = []protocol.Capability{}
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Daemon{cfg: cfg, backend: backend, log: log}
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
	log.Info("connected")
	if err := jsonrpc.Serve(ctx, conn, d.handler(u.Username, log)); err != nil {
		log.Error("connection", "err", err)
	}
}

func (d *Daemon) handler(user string, log *slog.Logger) jsonrpc.Handler {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		log.Info("call", "method", method)
		result, err := d.call(ctx, user, method, params)
		if err != nil {
			if _, ok := errors.AsType[*protocol.Error](err); !ok {
				log.Error("call failed", "method", method, "err", err)
				return nil, &protocol.Error{Code: protocol.CodeInternalError, Message: "internal Server error"}
			}
		}
		return result, err
	}
}

func (d *Daemon) call(ctx context.Context, user, method string, _ json.RawMessage) (any, error) {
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
	}
	return nil, &protocol.Error{Code: protocol.CodeMethodNotFound, Message: "unknown method " + method}
}
