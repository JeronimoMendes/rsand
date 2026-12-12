// Package testhost runs commands on the Linux test Host over SSH, as rsand
// does on a real Server Host.
package testhost

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const defaultHost = "lima-rsand"

// Main holds a machine-wide lock for the whole test binary, so parallel
// worktrees sharing one Host take turns.
func Main(m *testing.M) int {
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "rsand-integration.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

func Host() string {
	if h := os.Getenv("RSAND_TEST_HOST"); h != "" {
		return h
	}
	return defaultHost
}

// Run executes args on the Host and returns combined output, failing t on error.
func Run(t *testing.T, args ...string) string {
	t.Helper()
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	out, err := exec.Command("ssh", Host(), strings.Join(quoted, " ")).CombinedOutput()
	if err != nil {
		t.Fatalf("ssh %s %s: %v\n%s", Host(), strings.Join(args, " "), err, out)
	}
	return string(out)
}
