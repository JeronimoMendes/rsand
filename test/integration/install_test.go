//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestReleaseInstallPullsBaseImage(t *testing.T) {
	arch := map[string]string{"x86_64": "amd64", "aarch64": "arm64"}[strings.TrimSpace(testhost.Run(t, "uname", "-m"))]
	if arch == "" {
		t.Fatal("unsupported Host architecture")
	}
	dir := t.TempDir()
	server := filepath.Join(dir, "rsand-server")
	build := exec.Command("go", "build", "-ldflags", "-X github.com/JeronimoMendes/rsand/internal/version.Version=1.2.3", "-o", server, "../../cmd/rsand-server")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build release Server: %v\n%s", err, out)
	}
	fakeBin := filepath.Join(dir, "bin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	docker := "#!/bin/sh\ncase \"$1\" in\ninfo) echo '{\"sysbox-runc\":{}}' ;;\npull|build) echo \"$*\"; exit 42 ;;\nesac\n"
	for name, script := range map[string]string{"docker": docker, "systemctl": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(fakeBin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	remote := strings.TrimSpace(testhost.Run(t, "mktemp", "-d"))
	t.Cleanup(func() { testhost.Run(t, "rm", "-rf", remote) })
	if out, err := exec.Command("scp", "-q", "-r", server, fakeBin, testhost.Host()+":"+remote+"/").CombinedOutput(); err != nil {
		t.Fatalf("copy release Server: %v\n%s", err, out)
	}
	testhost.Run(t, "cp", remote+"/rsand-server", remote+"/rsand-serverd")

	path := fmt.Sprintf("%s/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", remote)
	out, err := exec.Command("ssh", testhost.Host(), "sudo", "env", "PATH="+path, remote+"/rsand-server", "install", "--xfs-size=no").CombinedOutput()
	if err == nil {
		t.Fatalf("release install succeeded with a fake docker pull:\n%s", out)
	}
	if !strings.Contains(string(out), "pull ghcr.io/jeronimomendes/rsand-base:1.2.3") {
		t.Fatalf("release install did not pull its published Base Image:\n%s", out)
	}
}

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
	got, err := c.GetSandbox(t.Context(), sandbox.Name)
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
