package functional_test

import (
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/backend/memory"
	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/daemon"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

func connect(t *testing.T) *client.Client {
	t.Helper()
	c, _ := connectTransport(t, defaultLimits, nil)
	return c
}

var defaultLimits = protocol.Limits{DefaultTTL: "8h", MaxTTL: "72h", CPU: 4, Memory: "8g"}

func connectWith(t *testing.T, limits protocol.Limits, allowedRegistries []string) *client.Client {
	t.Helper()
	c, _ := connectTransport(t, limits, allowedRegistries)
	return c
}

// connectTransport runs a daemon with the in-memory Backend and reaches it through
// the rsand-server bridge over the local-exec transport.
func connectTransport(t *testing.T, limits protocol.Limits, allowedRegistries []string) (*client.Client, transport.Transport) {
	t.Helper()
	return connectBackend(t, daemon.Config{Limits: limits, AllowedRegistries: allowedRegistries}, memory.New())
}

func connectBackend(t *testing.T, cfg daemon.Config, backend daemon.Backend) (*client.Client, transport.Transport) {
	t.Helper()
	ctx := t.Context()
	bin := filepath.Join(t.TempDir(), "rsand-server")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/rsand-server").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	// Unix socket paths are capped near 100 bytes, which t.TempDir() can exceed.
	dir, err := os.MkdirTemp("", "rsand")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(me.Gid)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Name, cfg.Group = "testsrv", group.Name
	d := daemon.New(cfg, backend)
	go func() { _ = d.Serve(ctx, ln) }()
	t.Setenv("RSAND_SOCKET", socket)

	tr := transport.LocalExec(bin)
	c, err := client.Connect(ctx, tr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, tr
}
