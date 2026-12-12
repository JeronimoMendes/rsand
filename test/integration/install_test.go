//go:build integration

package integration_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestInstallAndReinstall(t *testing.T) {
	if groups := strings.Fields(testhost.Run(t, "id", "-nG", testhost.Peer)); slices.Contains(groups, "docker") {
		t.Fatal("this test needs an rsand User without access to Docker on the Host")
	}
	connect := func(ctx context.Context) *client.Client {
		t.Helper()
		c, err := client.Connect(ctx, testhost.As(testhost.Peer))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	c := connect(t.Context())
	sandbox, err := c.CreateSandbox(t.Context(), protocol.SandboxCreateParams{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := connect(ctx).KillSandbox(ctx, sandbox.Name); err != nil {
			t.Error(err)
		}
	})
	if sandbox.Status != protocol.StatusRunning {
		t.Fatalf("after install, create returned %q, want running", sandbox.Status)
	}

	testhost.Run(t, "sudo", "rsand-server", "install")
	got, err := connect(t.Context()).GetSandbox(t.Context(), sandbox.Name)
	if err != nil || got.ID != sandbox.ID || got.Status != protocol.StatusRunning {
		t.Fatalf("after reinstall, get = %+v, %v; want the same Sandbox running", got, err)
	}
	if got := strings.TrimSpace(testhost.Run(t, "stat", "-c", "%a %U:%G", "/run/rsand/rsand.sock")); got != "660 root:rsand" {
		t.Fatalf("socket mode = %s, want 660 root:rsand", got)
	}
	if got := strings.TrimSpace(testhost.Run(t, "stat", "-c", "%a %U:%G", "/etc/rsand")); got != "700 root:root" {
		t.Fatalf("config directory mode = %s, want 700 root:root", got)
	}
}
