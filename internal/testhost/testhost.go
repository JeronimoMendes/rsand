// Package testhost runs commands on the Linux test Host over SSH, as rsand
// does on a real Server Host.
package testhost

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/transport"
)

const defaultHost = "lima-rsand"

// Outsider is an account on the Host outside the rsand group.
const Outsider = "rsand-outsider"

// Peer is a second account on the Host in the rsand group.
const Peer = "rsand-peer"

// As connects to the Server on the Host as user, through sudo.
func As(user string) transport.Transport {
	return transport.LocalExec("ssh", Host(), "sudo", "-u", user, "rsand-server", "--stdio")
}

// Main holds a machine-wide lock for the whole test binary, so parallel
// worktrees sharing one Host take turns, and deploys this tree's Server to it.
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
	_, file, _, _ := runtime.Caller(0)
	deploy := exec.Command(filepath.Join(filepath.Dir(file), "../../test/host/deploy.sh"))
	deploy.Stdout, deploy.Stderr = os.Stderr, os.Stderr
	if err := deploy.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "deploy:", err)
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
