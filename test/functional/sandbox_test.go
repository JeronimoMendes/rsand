package functional_test

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/protocol"
)

func TestCreateStreamsProgressThenListGetAndKill(t *testing.T) {
	ctx := t.Context()
	c := connect(t)

	var progress []protocol.SandboxStatus
	created, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, func(p protocol.SandboxProgress) {
		progress = append(progress, p.Status)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.SandboxStatus{protocol.StatusCreating, protocol.StatusBooting, protocol.StatusRunning}
	if !slices.Equal(progress, want) {
		t.Fatalf("progress = %v, want %v", progress, want)
	}
	if !regexp.MustCompile(`^[a-z]+-[a-z]+$`).MatchString(created.Name) {
		t.Fatalf("Server-chosen name = %q, want adjective-animal", created.Name)
	}
	if ttl := time.Until(created.ExpiresAt); ttl < 7*time.Hour || ttl > 8*time.Hour {
		t.Fatalf("expires in %s, want the default TTL of 8h", ttl)
	}

	named, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Name: "mine"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if named.Name != "mine" {
		t.Fatalf("name = %q, want mine", named.Name)
	}
	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Name: "mine"}, nil); protocol.CodeOf(err) != protocol.ErrNameTaken {
		t.Fatalf("second create of mine: err = %v, want name_taken", err)
	}

	got, err := c.GetSandbox(ctx, created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != created.Name || got.Status != protocol.StatusRunning {
		t.Fatalf("get = %+v", got)
	}

	for _, name := range []string{created.Name, "mine"} {
		if err := c.KillSandbox(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	sandboxes, err := c.ListSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sandboxes) != 0 {
		t.Fatalf("after kill, list = %+v", sandboxes)
	}
	if _, err := c.GetSandbox(ctx, created.Name); protocol.CodeOf(err) != protocol.ErrNotFound {
		t.Fatalf("get after kill: err = %v, want not_found", err)
	}
}
