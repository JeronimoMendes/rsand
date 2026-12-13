//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestForkKeepsTheEnvironmentButNotTheSession(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	project := t.TempDir()
	rsand := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append(args, "--server", testhost.Host())...)
		cmd.Dir = project
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, name := range []string{"fork-src", "fork-dst"} {
		t.Cleanup(func() { _, _ = rsand("kill", name) })
	}
	term := startTerminal(t, project, bin, "create", "--server", testhost.Host(), "--name", "fork-src", "--", "bash", "-c", "echo source-ready; exec bash")
	term.waitFor(`source-ready`)
	term.send(strings.Join([]string{
		`marker=$((6*7))`,
		`echo workspace-data > fork-marker`,
		`tar -cf - fork-marker | docker import - fork-test:local`,
		`mkdir .rsand`,
		`printf '#!/bin/sh\ndocker image inspect fork-test:local >/dev/null && echo fork-boot:$(cat fork-marker)\n' > .rsand/boot`,
		`chmod +x .rsand/boot`,
		`echo source-state-$marker`,
	}, " && ") + "\r")
	term.waitFor(`source-state-42`)

	out, err := rsand("create", "--detach", "--name", "fork-dst", "--from", "fork-src", "--template", "missing-template")
	if err != nil || !strings.Contains(out, "fork-boot:workspace-data") {
		t.Fatalf("create --from did not boot with the source workspace and inner image: %v\n%s", err, out)
	}
	c := connectSSH(t)
	if err := c.Require(protocol.CapFork); err != nil {
		t.Fatal(err)
	}
	fork, err := c.GetSandbox(t.Context(), "fork-dst")
	if err != nil || fork.Status != protocol.StatusRunning || fork.Source != (protocol.Source{Fork: "fork-src"}) {
		t.Fatalf("Fork = %+v, %v, want running with source fork:fork-src", fork, err)
	}
	attachedSandboxNetworkID(t, "fork-dst")
	if sessions, err := c.ListSessions(t.Context(), "fork-dst"); err != nil || len(sessions) != 0 {
		t.Fatalf("Fork Sessions = %+v, %v, want none", sessions, err)
	}
	if templates, err := c.ListTemplates(t.Context()); err != nil || len(templates) != 0 {
		t.Fatalf("Templates after Fork = %+v, %v, want none", templates, err)
	}
	term.send("echo source-resumed-$marker\r")
	term.waitFor(`source-resumed-42`)
}
