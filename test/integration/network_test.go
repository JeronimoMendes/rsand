//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestSandboxNetworkIsolatesUsersAndTheHostButAllowsInternet(t *testing.T) {
	ctx := t.Context()
	create := func(tr transport.Transport) string {
		t.Helper()
		c, err := client.Connect(context.WithoutCancel(ctx), tr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := c.KillSandbox(context.WithoutCancel(ctx), s.Name); err != nil {
				t.Error(err)
			}
		})
		return s.Name
	}
	run := func(t *testing.T, name string, args ...string) string {
		t.Helper()
		return testhost.Run(t, append([]string{"docker", "exec", "-u", "rsand", sandboxResource(name)}, args...)...)
	}
	owner := create(transport.SSH(testhost.Host()))
	peer := create(testhost.As(testhost.Peer))
	marker := ".rsand-test-network-" + rand.Text()
	run(t, owner, "sh", "-ec", `echo private >"$HOME/$1"`, "sh", marker)
	t.Cleanup(func() { run(t, owner, "sh", "-ec", `rm -f "$HOME/$1"`, "sh", marker) })
	run(t, owner, "docker", "run", "--detach", "--network", "host", "-v", "/home/rsand:/profile:ro", "busybox",
		"httpd", "-f", "-p", "8000", "-h", "/profile")
	ip := strings.TrimSpace(run(t, owner, "sh", "-ec", `ip -4 route get 1.1.1.1 | sed -n 's/.* src \([^ ]*\).*/\1/p'`))
	url := "http://" + ip + ":8000/" + marker
	if got := testhost.Run(t, "curl", "--noproxy", "*", "-fsS", "--retry", "5", "--retry-connrefused", "--max-time", "3", url); got != "private\n" {
		t.Fatalf("Host GET of the source Sandbox's Profile fixture = %q", got)
	}
	run(t, peer, "sh", "-ec", `test ! -e "$HOME/$1"`, "sh", marker)
	t.Run("other Sandbox", func(t *testing.T) {
		run(t, peer, "sh", "-ec", `code=0; curl --noproxy '*' -sS --connect-timeout 3 --max-time 4 "$1" || code=$?
case "$code" in 7|28) ;; *) echo "access to the source Sandbox: curl exited $code"; exit 1 ;; esac`, "sh", url)
	})
	t.Run("Host service", func(t *testing.T) {
		gateway := strings.TrimSpace(run(t, peer, "sh", "-ec", `ip -4 route show default | cut -d' ' -f3`))
		testhost.Run(t, "timeout", "3", "bash", "-ec", `exec 3<>"/dev/tcp/$1/22"`, "bash", gateway)
		run(t, peer, "bash", "-ec", `if timeout 3 bash -ec 'exec 3<>"/dev/tcp/$1/22"' bash "$1"; then
  echo 'the Host SSH service is reachable'; exit 1
fi`, "bash", gateway)
	})
	t.Run("Docker-published Host service", func(t *testing.T) {
		id := strings.TrimSpace(testhost.Run(t, "docker", "run", "--rm", "-d", "-p", "5000", "registry:2"))
		t.Cleanup(func() { testhost.Run(t, "docker", "rm", "-f", id) })
		port := strings.TrimSpace(testhost.Run(t, "docker", "inspect", "--format", `{{(index (index .NetworkSettings.Ports "5000/tcp") 0).HostPort}}`, id))
		gateway := strings.TrimSpace(run(t, peer, "sh", "-ec", `ip -4 route show default | cut -d' ' -f3`))
		url := "http://" + gateway + ":" + port + "/v2/"
		testhost.Run(t, "curl", "--noproxy", "*", "-fsS", "--retry", "5", "--retry-connrefused", "--max-time", "3", url)
		run(t, peer, "sh", "-ec", `code=0; curl --noproxy '*' -sS --connect-timeout 3 --max-time 4 "$1" || code=$?
case "$code" in 7|28) ;; *) echo "access to the published Host service: curl exited $code"; exit 1 ;; esac`, "sh", url)
	})
	t.Run("internet", func(t *testing.T) {
		run(t, peer, "curl", "--noproxy", "*", "-fsS", "--max-time", "15", "https://example.com/")
	})
}

func attachedSandboxNetworkID(t *testing.T, name string) string {
	t.Helper()
	resource := sandboxResource(name)
	format := `{{with index .NetworkSettings.Networks "` + resource + `"}}{{if .IPAddress}}{{.NetworkID}}{{end}}{{end}}`
	id := strings.TrimSpace(testhost.Run(t, "docker", "inspect", "--format", format, resource))
	if id == "" {
		t.Fatalf("Sandbox %s has no address on its own Docker network", name)
	}
	return id
}
