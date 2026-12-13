//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestCreateListKillOnDocker(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	rsand := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append(args, "--server", testhost.Host())...).CombinedOutput()
		if err != nil {
			t.Fatalf("rsand %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	out := rsand("create", "--detach")
	m := regexp.MustCompile(`Created ([a-z]+-[a-z]+),`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("create printed no Sandbox name:\n%s", out)
	}
	name := m[1]
	t.Cleanup(func() { _ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run() })
	if !regexp.MustCompile(`(?s)creating.*booting.*running`).MatchString(out) {
		t.Fatalf("create did not stream creating, booting, running:\n%s", out)
	}

	listedSize := func() int64 {
		t.Helper()
		out := rsand("list")
		row := regexp.MustCompile(`(?m)^` + name + `\s+running[^\n]*\s([0-9]+)$`).FindStringSubmatch(out)
		if !strings.Contains(out, "SIZE (BYTES)") || row == nil {
			t.Fatalf("list does not show %s running with its size:\n%s", name, out)
		}
		size, err := strconv.ParseInt(row[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return size
	}
	before := listedSize()
	testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(name), "truncate", "-s", "1048576", "/workspace/size-test")
	if got := listedSize() - before; got < 1048576 {
		t.Fatalf("list size increased by %d bytes after adding a 1 MiB workspace file", got)
	}

	c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.GetSandbox(t.Context(), name)
	_ = c.Close()
	if err != nil || got.Status != protocol.StatusRunning || got.Resources.CPU != 4 {
		t.Fatalf("sandbox.get = %+v, %v", got, err)
	}

	inner := testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(name), "sh", "-c", "id -u && docker run --rm hello-world")
	if !strings.HasPrefix(inner, "1000\n") || !strings.Contains(inner, "Hello from Docker!") {
		t.Fatalf("inner docker run hello-world as the Sandbox user:\n%s", inner)
	}

	rsand("kill", name)
	if out := strings.TrimSpace(rsand("list")); out != "No Sandboxes." {
		t.Fatalf("list after kill:\n%s", out)
	}
	if left := testhost.Run(t, "docker", "ps", "-aq", "--filter", "label=rsand.name="+name); left != "" {
		t.Fatalf("container left after kill: %s", left)
	}
	if left := testhost.Run(t, "sudo", "find", "/var/lib/rsand/sandboxes", "-mindepth", "1", "-maxdepth", "1", "-name", name); left != "" {
		t.Fatalf("data left on disk after kill: %s", left)
	}
	if left := sandboxNetworkID(t, name); left != "" {
		t.Fatalf("Docker network left after kill: %s", left)
	}
}

func sandboxResource(name string) string { return "rsand-" + name }

func sandboxNetworkID(t *testing.T, name string) string {
	t.Helper()
	return strings.TrimSpace(testhost.Run(t, "docker", "network", "ls", "--no-trunc", "--filter", "name=^"+sandboxResource(name)+"$", "--format", "{{.ID}}"))
}
