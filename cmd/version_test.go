package cmd_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBinariesPrintVersion(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"rsand", "rsand-server", "rsand-serverd"} {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(dir, name)
			ldflags := "-X github.com/JeronimoMendes/rsand/internal/version.Version=1.2.3"
			build := exec.Command("go", "build", "-ldflags", ldflags, "-o", bin, "./"+name)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			out, err := exec.Command(bin, "--version").Output()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := strings.TrimSpace(string(out)), name+" 1.2.3"; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}
