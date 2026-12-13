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
	const (
		image      = "busybox:1.36.1"
		firstName  = "registry"
		secondName = "cache-second"
	)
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
		testhost.Run(t, "curl", "-fsS", "--retry", "10", "--retry-all-errors", "--retry-delay", "1", "--max-time", "3", "http://"+gateway+":"+registrycache.Port+"/v2/")
	}

	testhost.Run(t, "sudo", "systemctl", "stop", "rsand-registry")
	testhost.Run(t, "sudo", "find", "/var/lib/rsand/registry", "-mindepth", "1", "-delete")
	testhost.Run(t, "sudo", "systemctl", "start", "rsand-registry")
	waitForCache()

	if got := strings.TrimSpace(testhost.Run(t, "docker", "port", registrycache.Container, registrycache.ProxyPort+"/tcp")); got != gateway+":"+registrycache.Port {
		t.Fatalf("cache listening on %q, want only the Docker bridge gateway", got)
	}

	first := connect(t.Context())
	create(first, firstName)
	testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(firstName), "docker", "pull", image)
	if got := testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(firstName), "curl", "-sS", "-o", "/dev/null", "-w", "%{http_code}", registrycache.Mirror+"/v2/_catalog"); got != "404" {
		t.Fatalf("cache catalog returned HTTP %s, want 404", got)
	}
	testhost.Run(t, "sudo", "test", "-d", "/var/lib/rsand/registry/docker/registry/v2/repositories/library/busybox")
	if err := first.KillSandbox(t.Context(), firstName); err != nil {
		t.Fatal(err)
	}

	testhost.Run(t, "sudo", "rsand-server", "install")
	testhost.Run(t, "sudo", "systemctl", "restart", "rsand-serverd", "rsand-registry")
	waitForCache()
	second := connect(t.Context())
	create(second, secondName)
	cacheIP := strings.TrimSpace(testhost.Run(t, "docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", registrycache.Container))
	bridge := strings.TrimSpace(testhost.Run(t, "docker", "network", "inspect", "--format", `{{index .Options "com.docker.network.bridge.name"}}`, sandboxResource(secondName)))
	rules := [][]string{
		{"DOCKER-USER", "-s", cacheIP, "-p", "tcp", "--dport", "443", "-j", "REJECT"},
		{"DOCKER-USER", "-i", bridge, "-p", "tcp", "--dport", "443", "-j", "REJECT"},
	}
	for _, rule := range rules {
		testhost.Run(t, append([]string{"sudo", "iptables", "-w", "-I"}, rule...)...)
		t.Cleanup(func() { testhost.Run(t, append([]string{"sudo", "iptables", "-w", "-D"}, rule...)...) })
	}

	testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(secondName), "docker", "pull", image)
}
