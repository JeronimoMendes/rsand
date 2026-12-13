//go:build integration

package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestTemplates(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	project := t.TempDir()
	rsandIn := func(dir string, args ...string) (string, error) {
		cmd := exec.Command(bin, append(args, "--server", testhost.Host())...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := rsandIn(project, args...)
		if err != nil {
			t.Fatalf("rsand %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	sh := func(name, user, script string) string {
		t.Helper()
		return testhost.Run(t, "docker", "exec", "-u", user, sandboxResource(name), "sh", "-c", script)
	}
	servicesUp := func(name string) string {
		t.Helper()
		return sh(name, "rsand", "docker ps --filter status=running --format '{{.Names}} {{.ID}}'")
	}
	t.Cleanup(func() {
		for _, name := range []string{"tpl-src", "tpl-a", "tpl-b"} {
			_, _ = rsandIn(project, "kill", name)
		}
		_, _ = rsandIn(project, "kill", "--template", "svc")
	})

	if out, err := rsandIn(project, "create", "--detach", "--template", "svc", "--image", "rsand/base:latest"); err == nil || !strings.Contains(out, "none of the others can be") {
		t.Fatalf("create accepted both --template and --image: err = %v\n%s", err, out)
	}
	must("create", "--detach", "--name", "tpl-src")
	testhost.Run(t, "bash", "-o", "pipefail", "-c", "docker image save rsand/base:latest | docker exec -i -u rsand rsand-tpl-src docker image load")
	sh("tpl-src", "rsand", `cd /workspace && mkdir .rsand &&
printf 'services:\n  svc:\n    image: rsand/base:latest\n    pull_policy: never\n    command: sleep infinity\n' >compose.yaml &&
printf '#!/bin/sh\ncd /workspace && docker compose up -d\n' >.rsand/boot && chmod +x .rsand/boot && .rsand/boot`)
	sh("tpl-src", "0", "touch /opt/installed")
	sh("tpl-src", "rsand", `touch "$HOME/template-private"`)
	testhost.Run(t, "docker", "exec", "-d", "-u", "rsand", "rsand-tpl-src", "sleep", "4242")
	process := `ps -C sleep -o pid=,args= | awk '$3==4242 {print $1}'`
	pid := sh("tpl-src", "0", process)
	if pid == "" {
		t.Fatal("background process not running in the source Sandbox")
	}
	inner := servicesUp("tpl-src")
	if !strings.Contains(inner, "svc") {
		t.Fatalf("inner service not up in the source Sandbox: %q", inner)
	}

	must("save", "tpl-src", "--name", "svc")
	if got := sh("tpl-src", "0", process); got != pid {
		t.Fatalf("after save, pid of the background process = %q, want %q", got, pid)
	}
	if got := servicesUp("tpl-src"); got != inner {
		t.Fatalf("after save, inner containers = %q, want %q", got, inner)
	}
	if out := must("list", "--templates"); !regexp.MustCompile(`svc\s+\S+\s+\d`).MatchString(out) {
		t.Fatalf("list --templates does not show svc with owner and size:\n%s", out)
	}

	must("create", "--detach", "--template", "svc", "--name", "tpl-a")
	if got := servicesUp("tpl-a"); !strings.Contains(got, "svc") {
		t.Fatalf("Sandbox from Template svc has no inner service up: %q", got)
	}
	sh("tpl-a", "rsand", "test -f /opt/installed && test -f /workspace/compose.yaml")

	peerCtx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	t.Cleanup(cancel)
	peer, err := client.Connect(peerCtx, testhost.As(testhost.Peer))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = peer.KillSandbox(peerCtx, "tpl-peer")
		_ = peer.KillSandbox(peerCtx, "tpl-missing")
		_ = peer.Close()
	})
	ps, err := peer.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Name: "tpl-peer", Template: "svc"}, nil)
	if err != nil || ps.Status != protocol.StatusRunning || ps.Source.Template != "svc" || ps.Owner != testhost.Peer {
		t.Fatalf("peer create from svc = %+v, %v", ps, err)
	}
	attachedSandboxNetworkID(t, "tpl-peer")
	if got := servicesUp("tpl-peer"); !strings.Contains(got, "svc") {
		t.Fatalf("peer's Sandbox from Template svc has no inner service up: %q", got)
	}
	sh("tpl-peer", "rsand", `if [ -e "$HOME/template-private" ]; then echo "the source User's home was included in the Template"; exit 1; fi`)
	if _, err := peer.SaveSandbox(t.Context(), "tpl-peer", "svc", true); protocol.CodeOf(err) != protocol.ErrNameTaken {
		t.Fatalf("peer saving over svc: err = %v, want name_taken", err)
	}
	if err := peer.DeleteTemplate(t.Context(), "svc"); protocol.CodeOf(err) != protocol.ErrForbidden {
		t.Fatalf("peer deleting svc: err = %v, want forbidden", err)
	}

	sh("tpl-src", "rsand", `printf '#!/bin/sh\necho hook broke\nexit 3\n' >/workspace/.rsand/boot`)
	if out, err := rsandIn(project, "save", "tpl-src", "--name", "svc"); err == nil || !strings.Contains(out, "--yes") {
		t.Fatalf("saving over own Template without confirmation: err = %v\n%s", err, out)
	}
	must("save", "tpl-src", "--name", "svc", "--yes")
	if err := os.WriteFile(filepath.Join(project, "rsand.yaml"), []byte("template: svc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	must("create", "--detach", "--name", "tpl-b", "--image", "rsand/base:latest")
	must("kill", "tpl-b")
	out, err := rsandIn(project, "create", "--detach", "--name", "tpl-b")
	if err == nil || !strings.Contains(out, "hook broke") || !strings.Contains(out, "boot_failed") {
		t.Fatalf("create from the project's template with a failing hook: err = %v\n%s", err, out)
	}
	c, err := client.Connect(t.Context(), transport.SSH(testhost.Host()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.GetSandbox(t.Context(), "tpl-b")
	_ = c.Close()
	if err != nil || got.Status != protocol.StatusBootFailed || got.Source.Template != "svc" {
		t.Fatalf("tpl-b = %+v, %v, want alive as boot_failed", got, err)
	}

	must("kill", "--template", "svc")
	if out := must("list", "--templates"); strings.Contains(out, "svc") {
		t.Fatalf("svc still listed after kill --template:\n%s", out)
	}
	if _, err := peer.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Name: "tpl-missing", Template: "svc"}, nil); protocol.CodeOf(err) != protocol.ErrNotFound {
		t.Fatalf("create from deleted svc: err = %v, want not_found", err)
	}
}
