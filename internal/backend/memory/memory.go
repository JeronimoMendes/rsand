// Package memory is an in-memory Backend for tests.
package memory

import (
	"context"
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
}

func New() *Backend { return &Backend{} }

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
	i := b.find(name)
	if i < 0 || b.sandboxes[i].Owner != owner {
		return protocol.Sandbox{}, notFound(name)
	}
	return b.sandboxes[i], nil
}

func (b *Backend) KillSandbox(_ context.Context, owner, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := b.find(name)
	if i < 0 || b.sandboxes[i].Owner != owner {
		return notFound(name)
	}
	b.sandboxes = slices.Delete(b.sandboxes, i, i+1)
	return nil
}

func (b *Backend) ExtendSandbox(_ context.Context, owner, name string, expiresAt time.Time) (protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := b.find(name)
	if i < 0 || b.sandboxes[i].Owner != owner {
		return protocol.Sandbox{}, notFound(name)
	}
	b.sandboxes[i].ExpiresAt = expiresAt
	return b.sandboxes[i], nil
}

func (b *Backend) AllSandboxes(context.Context) ([]protocol.Sandbox, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.sandboxes), nil
}

func (b *Backend) StartSandbox(ctx context.Context, owner, name string) error {
	_, err := b.GetSandbox(ctx, owner, name)
	return err
}

func (b *Backend) find(name string) int {
	return slices.IndexFunc(b.sandboxes, func(s protocol.Sandbox) bool { return s.Name == name })
}

func notFound(name string) error {
	return protocol.NewError(protocol.ErrNotFound, "no Sandbox named "+name)
}
