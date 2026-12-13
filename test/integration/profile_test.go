//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestProfilePushCopiesFilesIntoNewSandbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.MkdirTemp(home, ".rsand-profile-push-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(fixture) })
	base := filepath.Base(fixture)
	project := t.TempDir()
	skill := filepath.Join(fixture, "skills", "example")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("pushed skill\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "config"), []byte("pushed config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := "profile:\n  push: [~/" + base + "/skills, ~/" + base + "/config]\n"
	if err := os.WriteFile(filepath.Join(project, "rsand.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "--server", testhost.Host(), "profile", "push")
	cmd.Dir = project
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("profile push: %v\n%s", err, out)
	}

	c, err := client.Connect(ctx, transport.SSH(testhost.Host()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.KillSandbox(ctx, s.Name); err != nil {
			t.Error(err)
		}
	}()
	container := sandboxResource(s.Name)
	defer testhost.Run(t, "docker", "exec", "-u", "1000", container, "sh", "-ec", `rm -rf "$HOME/$1"`, "sh", base)
	got := testhost.Run(t, "docker", "exec", "-u", "1000", container, "sh", "-ec", `
		cd "$HOME/$1"
		cat skills/example/SKILL.md config
		test "$(stat -c '%u:%g' skills/example/SKILL.md)" = "$(id -u):$(id -g)"
	`, "sh", base)
	if got != "pushed skill\npushed config\n" {
		t.Fatalf("pushed Profile files: %q", got)
	}
}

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
		return testhost.Run(t, "docker", "exec", "-u", "1000", sandboxResource(name), "sh", "-ec", script)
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
