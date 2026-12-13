//go:build integration

package integration_test

import (
	"os"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/testhost"
)

func TestMain(m *testing.M) { os.Exit(testhost.Main(m)) }

func TestSysboxContainerRunsNestedDocker(t *testing.T) {
	script := `dockerd >/tmp/dockerd.log 2>&1 &
for i in $(seq 60); do docker info >/dev/null 2>&1 && break; sleep 1; done
docker run --rm hello-world`
	out := testhost.Run(t, "docker", "run", "--rm", "--runtime=sysbox-runc", "--add-host", "rsand-registry:host-gateway", "--entrypoint=sh", "rsand/base:latest", "-c", script)
	if !strings.Contains(out, "Hello from Docker!") {
		t.Fatalf("inner docker did not run hello-world:\n%s", out)
	}
	testhost.Run(t, "sudo", "test", "-d", "/var/lib/rsand/registry/docker/registry/v2/repositories/library/hello-world")
}
