//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestChoosingASandboxAndOwnership(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	rsand := func(args ...string) (string, error) {
		out, err := exec.Command(bin, append(args, "--server", testhost.Host())...).CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := rsand(args...)
		if err != nil {
			t.Fatalf("rsand %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	if out := strings.TrimSpace(must("list")); out != "No Sandboxes." {
		t.Fatalf("test needs a User with no Sandboxes, list:\n%s", out)
	}
	for _, name := range []string{"own-first", "own-second"} {
		t.Cleanup(func() { _, _ = rsand("kill", name) })
		must("create", "--detach", "--name", name)
	}

	out, err := rsand("kill")
	if err == nil || !strings.Contains(out, "own-first") || !strings.Contains(out, "own-second") {
		t.Fatalf("kill with no name and two Sandboxes: err = %v, want an error listing both:\n%s", err, out)
	}

	peer, err := client.Connect(t.Context(), testhost.As(testhost.Peer))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	if _, err := peer.GetSandbox(t.Context(), "own-first"); protocol.CodeOf(err) != protocol.ErrForbidden {
		t.Fatalf("peer get: err = %v, want forbidden", err)
	}
	if err := peer.KillSandbox(t.Context(), "own-first"); protocol.CodeOf(err) != protocol.ErrForbidden {
		t.Fatalf("peer kill: err = %v, want forbidden", err)
	}
	if _, err := peer.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Name: "own-first"}, nil); protocol.CodeOf(err) != protocol.ErrNameTaken {
		t.Fatalf("peer create: err = %v, want name_taken", err)
	}
	for origin, want := range map[string]protocol.ErrorCode{"own-first": protocol.ErrForbidden, "own-missing": protocol.ErrNotFound} {
		p := protocol.SandboxCreateParams{Name: "own-fork", From: origin, Image: "not an image"}
		if _, err := peer.CreateSandbox(t.Context(), p, nil); protocol.CodeOf(err) != want {
			_ = peer.KillSandbox(t.Context(), p.Name)
			t.Fatalf("peer create from %s: err = %v, want %s", origin, err, want)
		}
	}
	seen, err := peer.ListSandboxes(t.Context())
	if err != nil || slices.ContainsFunc(seen, func(s protocol.Sandbox) bool { return strings.HasPrefix(s.Name, "own-") }) {
		t.Fatalf("peer list = %+v, %v", seen, err)
	}

	must("kill", "own-first")
	if out := must("kill"); !strings.Contains(out, "Killed own-second.") {
		t.Fatalf("kill with no name and one Sandbox:\n%s", out)
	}
	if out := strings.TrimSpace(must("list")); out != "No Sandboxes." {
		t.Fatalf("list after kills:\n%s", out)
	}
}
