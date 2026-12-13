//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestBootHookRunsOnEveryStart(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "create", "--detach", "--server", testhost.Host()).CombinedOutput()
	if err != nil {
		t.Fatalf("rsand create: %v\n%s", err, out)
	}
	name := regexp.MustCompile(`Created ([a-z]+-[a-z]+),`).FindStringSubmatch(string(out))[1]
	t.Cleanup(func() { _ = exec.Command(bin, "kill", name, "--server", testhost.Host()).Run() })
	ctr := sandboxResource(name)

	writeHook := func(body string) {
		testhost.Run(t, "docker", "exec", "-u", "rsand", ctr, "sh", "-c",
			"mkdir -p /workspace/.rsand && printf '#!/bin/sh\\n%s\\n' \"$0\" >/workspace/.rsand/boot && chmod +x /workspace/.rsand/boot", body)
	}
	restartAndWait := func(want protocol.SandboxStatus) {
		t.Helper()
		testhost.Run(t, "sudo", "systemctl", "restart", "rsand-serverd")
		var got protocol.Sandbox
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
			c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
			if err != nil {
				continue
			}
			got, err = c.GetSandbox(t.Context(), name)
			_ = c.Close()
			if err == nil && (got.Status == protocol.StatusRunning || got.Status == protocol.StatusBootFailed) {
				break
			}
		}
		if got.Status == want {
			return
		}
		t.Fatalf("after daemon restart %s is %q, want %q", name, got.Status, want)
	}

	writeHook("id -u >>/workspace/boot.log; exit 1")
	restartAndWait(protocol.StatusBootFailed)
	if got := testhost.Run(t, "docker", "exec", "-u", "rsand", ctr, "cat", "/workspace/boot.log"); got != "1000\n" {
		t.Fatalf("boot hook log = %q, want it run once as the Sandbox user", got)
	}

	writeHook("docker info >/dev/null && echo ok >>/workspace/boot.log")
	testhost.Run(t, "docker", "stop", ctr)
	restartAndWait(protocol.StatusRunning)
	if got := testhost.Run(t, "docker", "exec", "-u", "rsand", ctr, "cat", "/workspace/boot.log"); !strings.HasSuffix(got, "ok\n") {
		t.Fatalf("boot hook did not run with inner Docker up after a Host restart: %q", got)
	}

	testhost.Run(t, "docker", "exec", "-u", "0", ctr, "sh", "-ec", "echo invalid-json >/etc/docker/daemon.json")
	restartAndWait(protocol.StatusBootFailed)
}
