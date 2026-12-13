//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

const (
	registryUser     = "rsand"
	registryPassword = "s3cret-registry-pw"
	privateImage     = "localhost:5000/rsand-private:test"
)

func TestServerConfigLimitsAndPrivateRegistry(t *testing.T) {
	ctx := t.Context()
	startPrivateRegistry(t)

	serverConfig(t, `
max_sandboxes: 1
cpu: 2
memory: 2g
allowed_registries: [localhost:5000]
`)
	c := connectSSH(t)
	if l := c.Hello.Limits; l.MaxSandboxes == nil || *l.MaxSandboxes != 1 || l.CPU != 2 || l.Memory != "2g" || l.DefaultTTL != "8h" {
		t.Fatalf("hello limits = %+v", l)
	}
	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Image: "alpine"}, nil); protocol.CodeOf(err) != protocol.ErrUnsupported {
		t.Fatalf("create from Docker Hub: err = %v, want unsupported", err)
	}
	_, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Image: privateImage}, nil)
	if protocol.CodeOf(err) != protocol.ErrImagePullFailed || err.Error() != "could not pull image "+privateImage {
		t.Fatalf("create from the private registry without credentials: err = %v, want a bare image_pull_failed", err)
	}

	s, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Resources != (protocol.Resources{CPU: 2, Memory: "2g"}) {
		t.Fatalf("resources = %+v, want the configured caps", s.Resources)
	}
	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{}, nil); protocol.CodeOf(err) != protocol.ErrQuota {
		t.Fatalf("create beyond max_sandboxes: err = %v, want quota", err)
	}
	if err := c.KillSandbox(ctx, s.Name); err != nil {
		t.Fatal(err)
	}

	serverConfig(t, `
allowed_registries: [localhost:5000]
registry_credentials:
  localhost:5000: {username: `+registryUser+`, password: `+registryPassword+`}
`)
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "create", "--detach", "--name", "private", "--image", privateImage, "--cpu", "1", "--memory", "1g", "--server", testhost.Host()).CombinedOutput()
	t.Cleanup(func() { _ = exec.Command(bin, "kill", "private", "--server", testhost.Host()).Run() })
	if err != nil {
		t.Fatalf("rsand create --image %s: %v\n%s", privateImage, err, out)
	}
	got, err := connectSSH(t).GetSandbox(ctx, "private")
	if err != nil || got.Source.Image != privateImage || got.Resources != (protocol.Resources{CPU: 1, Memory: "1g"}) {
		t.Fatalf("sandbox.get = %+v, %v", got, err)
	}
}

func connectSSH(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// serverConfig installs yaml as the Server config and restarts the daemon,
// restoring the default config when t ends.
func serverConfig(t *testing.T, yaml string) {
	t.Helper()
	restart := "sudo systemctl restart rsand-serverd && for i in $(seq 50); do [ -S /run/rsand/rsand.sock ] && exit 0; sleep 0.1; done; exit 1"
	t.Cleanup(func() {
		testhost.Run(t, "sh", "-c", "sudo rm -f /etc/rsand/server.yaml && sudo systemctl reset-failed rsand-serverd && "+restart)
	})
	testhost.Run(t, "sh", "-c", "sudo install -m 0600 /dev/null /etc/rsand/server.yaml && sudo tee /etc/rsand/server.yaml >/dev/null <<'EOF'\n"+yaml+"\nEOF\n"+restart)
}

// startPrivateRegistry runs a registry with basic auth on the Host holding
// privateImage, which the Host's Docker then forgets.
func startPrivateRegistry(t *testing.T) {
	t.Helper()
	testhost.Run(t, "sh", "-c", `set -e
docker rm -f rsand-test-registry >/dev/null 2>&1 || true
dir=$(mktemp -d)
docker run --rm --entrypoint htpasswd httpd:2-alpine -Bbn `+registryUser+` `+registryPassword+` >"$dir/htpasswd"
docker run -d --name rsand-test-registry -p 127.0.0.1:5000:5000 -v "$dir:/auth:ro" \
  -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=rsand -e REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd registry:2 >/dev/null
for i in $(seq 50); do curl -s -o /dev/null localhost:5000/v2/ && break; sleep 0.1; done
export DOCKER_CONFIG="$dir"
echo `+registryPassword+` | docker login -u `+registryUser+` --password-stdin localhost:5000 >/dev/null
docker tag rsand/base:latest `+privateImage+`
docker push -q `+privateImage+` >/dev/null
docker rmi `+privateImage+` >/dev/null`)
	t.Cleanup(func() {
		testhost.Run(t, "sh", "-c", "docker rm -f rsand-test-registry >/dev/null; docker rmi "+privateImage+" >/dev/null 2>&1 || true")
	})
}
