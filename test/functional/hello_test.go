package functional_test

import (
	"testing"

	"github.com/JeronimoMendes/rsand/protocol"
)

func TestHelloAndEmptyListOverLocalExec(t *testing.T) {
	c := connect(t)

	if c.Hello.Protocol != protocol.Version || c.Hello.Server != "testsrv" {
		t.Fatalf("hello = %+v", c.Hello)
	}
	if err := c.Require(protocol.CapTemplates); err == nil || err.Error() != "this Server doesn't support templates" {
		t.Fatalf("Require(templates) = %v", err)
	}
	sandboxes, err := c.ListSandboxes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(sandboxes) != 0 {
		t.Fatalf("sandboxes = %+v, want none", sandboxes)
	}
}
