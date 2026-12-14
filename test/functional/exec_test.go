package functional_test

import (
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/protocol"
)

func TestExecIsNotAvailableOnABackendThatCannotRunCommands(t *testing.T) {
	c, tr := connectTransport(t, defaultLimits, nil)
	if err := c.Require(protocol.CapExec); err == nil {
		t.Fatal("in-memory Backend advertises exec")
	}
	cmd := tr.Exec(t.Context(), protocol.ExecParams{Sandbox: "sandbox", Command: []string{"true"}})
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "this Server doesn't support exec") {
		t.Fatalf("exec on a Server without the capability: %q, %v", out, err)
	}
}
