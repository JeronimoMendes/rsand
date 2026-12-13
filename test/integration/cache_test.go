//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/registrycache"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestInnerDockerCacheServesSecondSandbox(t *testing.T) {
	const image = "busybox:1.36.1"
	connect := func(ctx context.Context) *client.Client {
		t.Helper()
		c, err := client.Connect(ctx, transport.SSH(testhost.Host()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	create := func(c *client.Client, name string) {
		t.Helper()
		_ = c.KillSandbox(t.Context(), name)
		if _, err := c.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Name: name}, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			c, err := client.Connect(ctx, transport.SSH(testhost.Host()))
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = c.Close() }()
			if err := c.KillSandbox(ctx, name); err != nil && protocol.CodeOf(err) != protocol.ErrNotFound {
				t.Error(err)
			}
		})
	}
	gateway := strings.TrimSpace(testhost.Run(t, "docker", "network", "inspect", "--format", "{{(index .IPAM.Config 0).Gateway}}", "bridge"))
	waitForCache := func() {
		t.Helper()
		testhost.Run(t, "curl", "-fsS", "--retry", "10", "--retry-all-errors", "--retry-delay", "1", "--max-time", "3", "http://"+gateway+":15000/v2/")
	}

	testhost.Run(t, "sudo", "systemctl", "stop", "rsand-registry")
	testhost.Run(t, "sudo", "find", "/var/lib/rsand/registry", "-mindepth", "1", "-delete")
	testhost.Run(t, "sudo", "systemctl", "start", "rsand-registry")
	waitForCache()

	if got := strings.TrimSpace(testhost.Run(t, "docker", "port", registrycache.Container, "5000/tcp")); got != gateway+":15000" {
		t.Fatalf("cache listening on %q, want only the Docker bridge gateway", got)
	}

	first := connect(t.Context())
	create(first, "registry")
	testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-registry", "docker", "pull", image)
	if got := testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-registry", "curl", "-sS", "-o", "/dev/null", "-w", "%{http_code}", registrycache.Mirror+"/v2/_catalog"); got != "404" {
		t.Fatalf("cache catalog returned HTTP %s, want 404", got)
	}
	testhost.Run(t, "sudo", "test", "-d", "/var/lib/rsand/registry/docker/registry/v2/repositories/library/busybox")
	if err := first.KillSandbox(t.Context(), "registry"); err != nil {
		t.Fatal(err)
	}

	testhost.Run(t, "sudo", "rsand-server", "install")
	testhost.Run(t, "sudo", "systemctl", "restart", "rsand-serverd", "rsand-registry")
	waitForCache()
	second := connect(t.Context())
	create(second, "cache-second")
	if got := strings.TrimSpace(testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-cache-second", "docker", "info", "--format", "{{json .RegistryConfig.Mirrors}}")); got != `["http://rsand-registry:15000/"]` {
		t.Fatalf("inner registry mirrors = %s", got)
	}

	cacheIP := strings.TrimSpace(testhost.Run(t, "docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", registrycache.Container))
	bridge := strings.TrimSpace(testhost.Run(t, "docker", "network", "inspect", "--format", `{{index .Options "com.docker.network.bridge.name"}}`, "rsand-cache-second"))
	rules := [][]string{
		{"DOCKER-USER", "-s", cacheIP, "-p", "tcp", "--dport", "443", "-j", "REJECT"},
		{"DOCKER-USER", "-i", bridge, "-p", "tcp", "--dport", "443", "-j", "REJECT"},
	}
	for _, rule := range rules {
		rule := rule
		testhost.Run(t, append([]string{"sudo", "iptables", "-w", "-I"}, rule...)...)
		t.Cleanup(func() { testhost.Run(t, append([]string{"sudo", "iptables", "-w", "-D"}, rule...)...) })
	}

	testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-cache-second", "docker", "pull", image)
}

func TestInnerDockerRegistryMirrorConfig(t *testing.T) {
	tests := []struct {
		name  string
		yaml  string
		want  string
		image string
	}{
		{name: "disabled", yaml: "registry_mirror: \"\"\n", want: "[]", image: "busybox:1.36.1"},
		{name: "external", yaml: "registry_mirror: http://mirror.example.com:5000\n", want: `["http://mirror.example.com:5000/"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serverConfig(t, tt.yaml)
			c := connectSSH(t)
			name := "cache-" + tt.name
			_ = c.KillSandbox(t.Context(), name)
			if _, err := c.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Name: name}, nil); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.KillSandbox(context.Background(), name) }()
			if got := strings.TrimSpace(testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-"+name, "docker", "info", "--format", "{{json .RegistryConfig.Mirrors}}")); got != tt.want {
				t.Fatalf("inner registry mirrors = %s, want %s", got, tt.want)
			}
			if tt.image != "" {
				testhost.Run(t, "docker", "exec", "-u", "rsand", "rsand-"+name, "docker", "pull", tt.image)
			}
		})
	}
}
