// Package memory is an in-memory Backend for tests, and the daemon's Backend
// until the Docker Backend exists.
package memory

import (
	"context"
	"sync"

	"github.com/JeronimoMendes/rsand/protocol"
)

type Backend struct {
	mu        sync.Mutex
	sandboxes []protocol.Sandbox
}

func New() *Backend { return &Backend{} }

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
