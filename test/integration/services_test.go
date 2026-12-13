//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

const compose = `services:
  web:
    image: busybox
    command: sh -c "mkdir /www && echo hello from web > /www/index.html && httpd -f -p 80 -h /www"
    ports: ["%d:80"]
  dashboard:
    image: busybox
    command: sh -c "mkdir /www && echo hello from dashboard > /www/index.html && httpd -f -p 80 -h /www"
    ports: ["%d:80"]
  worker:
    image: busybox
    command: sleep infinity
`

func TestForwardServiceOpensAPortPublishedByTheInnerCompose(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	const name = "services-test"
	_ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run()
	if out, err := exec.Command(bin, "create", "--detach", "--name", name, "--server", testhost.Host()).CombinedOutput(); err != nil {
		t.Fatalf("rsand create: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run() })
	web, dashboard := freePort(t), freePort(t)
	testhost.Run(t, "docker", "exec", "-u", "rsand", "-w", "/workspace", sandboxResource(name), "sh", "-c",
		`printf '%s' "$0" > compose.yaml && docker compose up -d`, fmt.Sprintf(compose, web, dashboard))

	c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Require(protocol.CapServices); err != nil {
		t.Fatal(err)
	}
	services, err := c.ListServices(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.Service{{Name: "dashboard", Ports: []int{dashboard}}, {Name: "web", Ports: []int{web}}}
	if !reflect.DeepEqual(services, want) {
		t.Fatalf("services = %v, want %v", services, want)
	}

	t.Run("named service", func(t *testing.T) {
		local := freePort(t)
		check := startForward(t, bin, name, fmt.Sprint(local), "--service", "web")
		check(local, "hello from web\n")
	})
	t.Run("all published services", func(t *testing.T) {
		check := startForward(t, bin, name)
		check(web, "hello from web\n")
		check(dashboard, "hello from dashboard\n")
	})

	for _, svc := range []string{"worker", "nope"} {
		out, err := exec.Command(bin, "forward", name, "--service", svc, "--server", testhost.Host()).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "no published service named "+svc) {
			t.Errorf("forward --service %s: %v\n%s", svc, err, out)
		}
		out = []byte(testhost.Run(t, "python3", "-c", dialService, name, svc))
		var reply protocol.Response
		if err := json.Unmarshal(out, &reply); err != nil {
			t.Fatalf("dial reply %q: %v", out, err)
		}
		if reply.Error == nil || protocol.CodeOf(reply.Error) != protocol.ErrNotFound {
			t.Errorf("dial service %s: reply = %s, want not_found", svc, out)
		}
	}
}

const dialService = `import json, socket, sys
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(5)
    s.connect('/run/rsand/rsand.sock')
    req = dict(jsonrpc='2.0', id=1, method='dial', params=dict(sandbox=sys.argv[1], service=sys.argv[2]))
    s.sendall(json.dumps(req).encode() + b'\n')
    print(s.makefile().readline(), end='')
`

func startForward(t *testing.T, bin string, args ...string) func(port int, want string) {
	t.Helper()
	forward := exec.Command(bin, append([]string{"forward", "--server", testhost.Host()}, args...)...)
	var stderr strings.Builder
	forward.Stderr = &stderr
	if err := forward.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() { _ = forward.Process.Kill(); _ = forward.Wait() })
	t.Cleanup(stop)
	httpClient := http.Client{Timeout: 2 * time.Second}
	return func(port int, want string) {
		t.Helper()
		url := fmt.Sprintf("http://127.0.0.1:%d/", port)
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(300 * time.Millisecond) {
			resp, err := httpClient.Get(url)
			var body []byte
			if err == nil {
				body, err = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err == nil && string(body) == want {
					return
				}
			}
			if time.Now().After(deadline) {
				stop()
				t.Fatalf("GET %s = %q, %v; want %q\nrsand forward stderr:\n%s", url, body, err, want, stderr.String())
			}
		}
	}
}
