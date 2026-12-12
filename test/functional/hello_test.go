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

func TestHelloAndEmptyListOverLocalExec(t *testing.T) {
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
	d := daemon.New(daemon.Config{Name: "testsrv", Group: group.Name}, memory.New())
	go func() { _ = d.Serve(ctx, ln) }()
	t.Setenv("RSAND_SOCKET", socket)

	c, err := client.Connect(ctx, transport.LocalExec(bin, "--stdio"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	if c.Hello.Protocol != protocol.Version || c.Hello.Server != "testsrv" {
		t.Fatalf("hello = %+v", c.Hello)
	}
	if err := c.Require(protocol.CapTemplates); err == nil || err.Error() != "this Server doesn't support templates" {
		t.Fatalf("Require(templates) = %v", err)
	}
	sandboxes, err := c.ListSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sandboxes) != 0 {
		t.Fatalf("sandboxes = %+v, want none", sandboxes)
	}
}
