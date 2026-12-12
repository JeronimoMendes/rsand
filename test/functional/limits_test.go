package functional_test

import (
	"encoding/json"
	"testing"

	"github.com/JeronimoMendes/rsand/protocol"
)

func TestCreateWithinTheServerLimits(t *testing.T) {
	ctx := t.Context()
	one := 1
	limits := protocol.Limits{DefaultTTL: "2h", MaxTTL: "24h", MaxSandboxes: &one, CPU: 2, Memory: "4g"}
	c := connectWith(t, limits, []string{"ghcr.io"})

	if got := c.Hello.Limits; got.DefaultTTL != "2h" || got.MaxTTL != "24h" || got.MaxSandboxes == nil || *got.MaxSandboxes != 1 || got.CPU != 2 || got.Memory != "4g" {
		t.Fatalf("hello limits = %+v", got)
	}

	for _, p := range []protocol.SandboxCreateParams{{CPU: 3}, {Memory: "5g"}} {
		if _, err := c.CreateSandbox(ctx, p, nil); protocol.CodeOf(err) != protocol.ErrQuota {
			t.Fatalf("create %+v: err = %v, want quota", p, err)
		}
	}
	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Image: "alpine"}, nil); protocol.CodeOf(err) != protocol.ErrUnsupported {
		t.Fatalf("create from Docker Hub: err = %v, want unsupported", err)
	}

	s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{
		Image:        "ghcr.io/acme/dev:1",
		CPU:          1,
		Memory:       "512m",
		RegistryAuth: json.RawMessage(`{"ghcr.io":{"username":"ignored"}}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Source.Image != "ghcr.io/acme/dev:1" || s.Resources != (protocol.Resources{CPU: 1, Memory: "512m"}) {
		t.Fatalf("created %+v", s)
	}

	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil); protocol.CodeOf(err) != protocol.ErrQuota {
		t.Fatalf("create beyond max_sandboxes: err = %v, want quota", err)
	}
}
