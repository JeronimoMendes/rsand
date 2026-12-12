//go:build integration

package integration_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/internal/transport"
)

func TestListOverSSHIsEmptyAndLogsTheUser(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	login := strings.TrimSpace(testhost.Run(t, "id", "-un"))
	since := strings.TrimSpace(testhost.Run(t, "date", "+@%s"))

	out, err := exec.Command(bin, "list", "--server", testhost.Host()).CombinedOutput()
	if err != nil {
		t.Fatalf("rsand list: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "No Sandboxes." {
		t.Fatalf("rsand list printed %q", got)
	}

	logs := testhost.Run(t, "sudo", "journalctl", "-u", "rsand-serverd", "--since", since, "-o", "cat")
	if !strings.Contains(logs, "msg=connected user="+login) {
		t.Fatalf("daemon did not log the connection as %s:\n%s", login, logs)
	}
}

func TestUserOutsideTheRsandGroupIsRejected(t *testing.T) {
	outsider := transport.LocalExec("ssh", testhost.Host(), "sudo", "-u", testhost.Outsider, "rsand-server", "--stdio")
	_, err := client.Connect(t.Context(), outsider)
	if err == nil || !strings.Contains(err.Error(), "not in the rsand group") {
		t.Fatalf("Connect as %s: err = %v, want rejection", testhost.Outsider, err)
	}
}
