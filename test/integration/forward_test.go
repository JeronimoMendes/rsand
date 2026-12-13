//go:build integration

package integration_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/testhost"
)

func TestForwardReachesAnHTTPServerInTheSandbox(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	const name = "forward-test"
	_ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run()
	if out, err := exec.Command(bin, "create", "--detach", "--name", name, "--server", testhost.Host()).CombinedOutput(); err != nil {
		t.Fatalf("rsand create: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run() })
	testhost.Run(t, "docker", "exec", "-u", "rsand", sandboxResource(name), "docker", "run", "-d", "-p", "8000:8000", "busybox",
		"sh", "-c", "mkdir /www && echo hello from the Sandbox > /www/index.html && httpd -f -p 8000 -h /www")

	local := freePort(t)
	forward := exec.Command(bin, "forward", name, fmt.Sprintf("%d:8000", local), "--server", testhost.Host())
	var stderr strings.Builder
	forward.Stderr = &stderr
	if err := forward.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = forward.Process.Kill(); _ = forward.Wait() })

	url := fmt.Sprintf("http://localhost:%d/", local)
	get := func() (string, error) {
		resp, err := http.Get(url)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		body, err := get()
		if err == nil && body == "hello from the Sandbox\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s = %q, %v\nrsand forward stderr:\n%s", url, body, err, stderr.String())
		}
		time.Sleep(500 * time.Millisecond)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if body, err := get(); err != nil || body != "hello from the Sandbox\n" {
				t.Errorf("concurrent GET = %q, %v", body, err)
			}
		})
	}
	wg.Wait()
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}
