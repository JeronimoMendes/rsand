//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestProfileIsSharedByOneUserAndSurvivesDestroy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	login, peer := transport.SSH(testhost.Host()), testhost.As(testhost.Peer)
	connect := func(ctx context.Context, tr transport.Transport) *client.Client {
		t.Helper()
		c, err := client.Connect(ctx, tr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	create := func(c *client.Client, tr transport.Transport) string {
		t.Helper()
		s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			if err := connect(ctx, tr).KillSandbox(ctx, s.Name); err != nil && protocol.CodeOf(err) != protocol.ErrNotFound {
				t.Error(err)
			}
		})
		return s.Name
	}
	kill := func(c *client.Client, name string) {
		t.Helper()
		if err := c.KillSandbox(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	inSandbox := func(name, script string) string {
		t.Helper()
		return testhost.Run(t, "docker", "exec", "-u", "1000", "rsand-"+name, "sh", "-ec", script)
	}
	marker := `"$HOME/.rsand-test-profile-` + rand.Text() + `"`
	checkMarker := func(name string) {
		t.Helper()
		if got := inSandbox(name, "cat "+marker); got != "profile-data\n" {
			t.Fatalf("%s: Profile marker = %q, want profile-data", name, got)
		}
	}

	owner := connect(ctx, login)
	first := create(owner, login)
	inSandbox(first, "printf 'profile-data\\n' > "+marker)
	concurrent := create(owner, login)
	checkMarker(concurrent)

	other := connect(ctx, peer)
	separate := create(other, peer)
	inSandbox(separate, "test ! -e "+marker)
	kill(other, separate)
	_ = other.Close()
	kill(owner, concurrent)
	kill(owner, first)

	testhost.Run(t, "sudo", "rsand-server", "install")
	expiring := create(owner, login)
	checkMarker(expiring)
	if _, err := owner.ExtendSandbox(ctx, protocol.SandboxExtendParams{Name: expiring, TTL: "5s"}); err != nil {
		t.Fatal(err)
	}
	_ = owner.Close()
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(time.Second) {
		if left := testhost.Run(t, "docker", "ps", "-aq", "--filter", "label=rsand.name="+expiring); strings.TrimSpace(left) == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Sandbox %s was not destroyed at Expiry", expiring)
		}
	}

	last := create(connect(ctx, login), login)
	checkMarker(last)
	inSandbox(last, "rm "+marker)
}
