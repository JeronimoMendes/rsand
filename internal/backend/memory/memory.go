// Package memory is an in-memory Backend for tests.
package memory

import (
	"context"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/protocol"
)

type Backend struct {
	mu        sync.Mutex
	nextID    int
	sandboxes []protocol.Sandbox
	notices   map[string][]string
}

func New() *Backend { return &Backend{notices: map[string][]string{}} }

func (b *Backend) CreateSandbox(_ context.Context, spec daemon.SandboxSpec, progress daemon.Progress) (protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.find(spec.Name) >= 0 {
		return protocol.Sandbox{}, protocol.NewError(protocol.ErrNameTaken, "a Sandbox named "+spec.Name+" already exists")
	}
	progress(protocol.StatusCreating, "")
	progress(protocol.StatusBooting, "")
	b.nextID++
	s := protocol.Sandbox{
		ID:        strconv.Itoa(b.nextID),
		Name:      spec.Name,
		Owner:     spec.Owner,
		Status:    protocol.StatusRunning,
		Source:    protocol.Source{Image: spec.Image},
		CreatedAt: time.Now().UTC(),
		ExpiresAt: spec.ExpiresAt,
		Resources: spec.Resources,
		Sessions:  []protocol.Session{},
	}
	b.sandboxes = append(b.sandboxes, s)
	return s, nil
}

func (b *Backend) ListSandboxes(_ context.Context, owner string) ([]protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []protocol.Sandbox
	for _, s := range b.sandboxes {
		if s.Owner == owner {
			out = append(out, s)
		}
	}
	return out, nil
}

func (b *Backend) GetSandbox(_ context.Context, owner, name string) (protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.owned(owner, name)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	return b.sandboxes[i], nil
}

func (b *Backend) KillSandbox(_ context.Context, owner, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.owned(owner, name)
	if err != nil {
		return err
	}
	b.sandboxes = slices.Delete(b.sandboxes, i, i+1)
	return nil
}

func (b *Backend) ExtendSandbox(_ context.Context, owner, name string, expiresAt time.Time) (protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.owned(owner, name)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	b.sandboxes[i].ExpiresAt = expiresAt
	return b.sandboxes[i], nil
}

func (b *Backend) AllSandboxes(context.Context) ([]protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.sandboxes), nil
}

// DialSandbox treats the Host's loopback as every Sandbox's interface.
func (b *Backend) DialSandbox(ctx context.Context, owner, name string, port int) (net.Conn, error) {
	if _, err := b.GetSandbox(ctx, owner, name); err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// ListServices reports no services: nothing runs inside these Sandboxes.
func (b *Backend) ListServices(ctx context.Context, owner, name string) ([]protocol.Service, error) {
	_, err := b.GetSandbox(ctx, owner, name)
	return nil, err
}

func (b *Backend) find(name string) int {
	return slices.IndexFunc(b.sandboxes, func(s protocol.Sandbox) bool { return s.Name == name })
}

func (b *Backend) owned(owner, name string) (int, error) {
	i := b.find(name)
	switch {
	case i < 0:
		return -1, protocol.NewError(protocol.ErrNotFound, "no Sandbox named "+name)
	case b.sandboxes[i].Owner != owner:
		return -1, protocol.NewError(protocol.ErrForbidden, "Sandbox "+name+" belongs to another User")
	}
	return i, nil
}

func (b *Backend) ListSessions(ctx context.Context, owner, sandbox string) ([]protocol.Session, error) {
	s, err := b.GetSandbox(ctx, owner, sandbox)
	return s.Sessions, err
}

func (b *Backend) StartSession(context.Context, string, string, daemon.SessionSpec) (protocol.Session, error) {
	return protocol.Session{}, errNoSessions
}

func (b *Backend) AttachSession(context.Context, string, string, string, daemon.TTY) error {
	return errNoSessions
}

func (b *Backend) SessionHistory(context.Context, string, string, string, io.Writer) error {
	return errNoSessions
}

func (b *Backend) NotifySessions(ctx context.Context, expected protocol.Sandbox, message string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.owned(expected.Owner, expected.Name)
	if err != nil {
		return err
	}
	s := b.sandboxes[i]
	if ctx.Err() == nil && s.ID == expected.ID && s.ExpiresAt.Equal(expected.ExpiresAt) {
		b.notices[s.Name] = append(b.notices[s.Name], message)
	}
	return nil
}

func (b *Backend) Notices(sandbox string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.notices[sandbox])
}

var errNoSessions = protocol.NewError(protocol.ErrUnsupported, "the in-memory Backend runs no Sessions")
