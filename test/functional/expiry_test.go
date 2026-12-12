package functional_test

import (
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/protocol"
)

func expiresIn(t *testing.T, s protocol.Sandbox, want time.Duration) {
	t.Helper()
	if got := time.Until(s.ExpiresAt); got > want || got < want-time.Minute {
		t.Fatalf("%s expires in %s, want %s", s.Name, got, want)
	}
}

func TestTTLIsClampedOnCreateAndExtend(t *testing.T) {
	ctx := t.Context()
	c := connect(t)

	s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Name: "long", TTL: "100h"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expiresIn(t, s, 72*time.Hour)

	s, err = c.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: "long", TTL: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	expiresIn(t, s, time.Hour)
	if got, _ := c.GetSandbox(ctx, "long"); !got.ExpiresAt.Equal(s.ExpiresAt) {
		t.Fatalf("get after extend: expires_at = %s, want %s", got.ExpiresAt, s.ExpiresAt)
	}

	s, err = c.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: "long", TTL: "1000h"})
	if err != nil {
		t.Fatal(err)
	}
	expiresIn(t, s, 72*time.Hour)

	if _, err := c.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: "nope"}); protocol.CodeOf(err) != protocol.ErrNotFound {
		t.Fatalf("extend of a missing Sandbox: err = %v, want not_found", err)
	}
}

func TestSandboxIsDestroyedAtExpiryUnlessExtended(t *testing.T) {
	ctx := t.Context()
	c := connect(t)

	start := time.Now()
	for _, name := range []string{"short", "extended"} {
		if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Name: name, TTL: "3s"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: "extended", TTL: "1h"}); err != nil {
		t.Fatal(err)
	}

	time.Sleep(time.Until(start.Add(5 * time.Second)))
	sandboxes, err := c.ListSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sandboxes) != 1 || sandboxes[0].Name != "extended" {
		t.Fatalf("after Expiry, list = %+v, want only extended", sandboxes)
	}
}
