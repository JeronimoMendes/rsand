//go:build integration

package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/testhost"
)

func TestListPicksTheServerFromTheProjectRsandYAML(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rsand")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	project := t.TempDir()
	yaml := "servers:\n  rsand-test-vm: { host: " + testhost.Host() + " }\ndefault: rsand-test-vm\n"
	if err := os.WriteFile(filepath.Join(project, "rsand.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(project, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "list")
	cmd.Dir = sub
	cmd.Env = append(os.Environ(), "RSAND_SERVER=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rsand list: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "No Sandboxes." {
		t.Fatalf("rsand list printed %q", got)
	}
}
